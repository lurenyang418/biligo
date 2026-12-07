// Package downloader fetches media to a staging file and publishes only a complete result.
package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var (
	ErrDestinationExists = errors.New("download destination already exists")
	ErrInProgress        = errors.New("download already in progress")
	ErrIntegrity         = errors.New("download integrity check failed")
	errRangeIgnored      = errors.New("server ignored requested range")
)

type Options struct {
	Client      *http.Client
	Workers     int
	ChunkSize   int64
	Attempts    int
	IdleTimeout time.Duration
}

type Request struct {
	// ID identifies one immutable media rendition across refreshed URLs.
	ID      string
	URLs    []string
	Headers http.Header
	// Destination is relative to the configured media directory.
	Destination string
	// SHA256 is optional. A strong ETag is required for resume without a digest.
	SHA256 string
	// Progress runs serially after a range is committed or a full stream advances.
	Progress func(Progress)
}

type Progress struct {
	Received int64
	// Total is -1 if the server does not provide the size.
	Total int64
	// Baseline marks the start of a transfer, including any already saved ranges.
	Baseline bool
}

type Downloader struct {
	root      string
	client    *http.Client
	workers   int
	chunkSize int64
	attempts  int
	idle      time.Duration
}

const DefaultWorkers = 4

func New(root string, options Options) *Downloader {
	client := &http.Client{}
	if options.Client != nil {
		*client = *options.Client
	} else if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport := base.Clone()
		transport.ResponseHeaderTimeout = 30 * time.Second
		client.Transport = transport
	}
	checkRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		previous := via[len(via)-1]
		if req.URL.Scheme != "https" && req.URL.Scheme != "http" ||
			previous.URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("unsupported download redirect")
		}
		if len(via) >= 10 {
			return errors.New("too many download redirects")
		}
		if checkRedirect != nil {
			if err := checkRedirect(req, via); err != nil {
				return err
			}
		}
		origin := via[0]
		if !strings.EqualFold(req.URL.Host, origin.URL.Host) || req.URL.Scheme != origin.URL.Scheme ||
			!strings.EqualFold(req.URL.Host, previous.URL.Host) || req.URL.Scheme != previous.URL.Scheme {
			// Do not forward authentication or a signed CDN URL to a new origin.
			req.Header.Del("Cookie")
			req.Header.Del("Authorization")
			req.Header.Del("Referer")
		}
		return nil
	}
	d := &Downloader{root: root, client: client, workers: options.Workers, chunkSize: options.ChunkSize, attempts: options.Attempts, idle: options.IdleTimeout}
	if d.workers <= 0 {
		d.workers = DefaultWorkers
	}
	d.workers = min(d.workers, 32)
	if d.chunkSize <= 0 {
		d.chunkSize = 16 << 20
	}
	if d.attempts <= 0 {
		d.attempts = 3
	}
	if d.idle <= 0 {
		d.idle = 30 * time.Second
	}
	return d
}

// WithWorkers shares the transport and immutable settings while selecting a
// per-task range concurrency. A running download keeps its own worker count.
func (d *Downloader) WithWorkers(workers int) *Downloader {
	next := *d
	next.workers = min(32, max(1, workers))
	return &next
}

func (d *Downloader) Download(ctx context.Context, job Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if job.ID == "" || len(job.URLs) == 0 || !filepath.IsLocal(job.Destination) {
		return errors.New("download requires a resource ID, URL and relative destination")
	}
	dest := filepath.Clean(job.Destination)
	for _, part := range strings.Split(dest, string(filepath.Separator)) {
		if part == "." || strings.HasSuffix(part, ".biligo-download") {
			return errors.New("invalid download destination")
		}
	}
	if job.SHA256 != "" {
		sum, err := hex.DecodeString(job.SHA256)
		if err != nil || len(sum) != sha256.Size {
			return errors.New("invalid SHA256")
		}
		job.SHA256 = strings.ToLower(job.SHA256)
	}
	for _, address := range job.URLs {
		u, err := url.Parse(address)
		if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("invalid download URL")
		}
	}

	root, err := os.OpenRoot(d.root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	work := filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".biligo-download")
	if err := root.Mkdir(work, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := root.OpenRoot(work)
	if err != nil {
		return err
	}
	defer dir.Close()
	lock, err := dir.OpenFile("lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrInProgress
		}
		return err
	}
	if _, err := root.Lstat(dest); err == nil {
		return ErrDestinationExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	candidates := d.probeCandidates(ctx, job)
	if err := ctx.Err(); err != nil {
		return err
	}
	var transferErr error
	var ready string
	groups := compatibleGroups(job, candidates)
	state := loadResume(dir)
	for i, group := range groups {
		if state.matches(job, group[0], d.chunkSize) {
			groups[0], groups[i] = groups[i], groups[0]
			break
		}
	}
	if len(groups) != 0 {
		group := groups[0]
		transferErr = d.downloadRanges(ctx, job, dir, group)
		if transferErr == nil {
			ready = "ranges.part"
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else if errors.Is(transferErr, syscall.ENOSPC) {
			return transferErr
		}
	}
	if ready == "" {
		if err := d.downloadFull(ctx, job, dir, candidates); err != nil {
			_ = dir.Remove("full.part")
			return errors.Join(transferErr, err)
		}
		ready = "full.part"
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Linking within the destination directory publishes atomically without
	// overwriting another file that appeared while the download was active.
	if err := root.Link(filepath.Join(work, ready), dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrDestinationExists
		}
		return fmt.Errorf("publish download: %w", err)
	}
	parent, err := root.Open(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := parent.Sync(); err != nil {
		return err
	}
	_ = dir.Remove("ranges.part")
	_ = dir.Remove("full.part")
	_ = dir.Remove("resume.json")
	return nil
}

func verify(ctx context.Context, file *os.File, size int64, digest string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size || size <= 0 {
		return ErrIntegrity
	}
	if digest != "" {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, contextReader{ctx: ctx, r: file}); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != digest {
			return ErrIntegrity
		}
	}
	return file.Sync()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
