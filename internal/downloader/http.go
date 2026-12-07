package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type candidate struct {
	url    string
	size   int64
	etag   string
	ranges bool
}

func strongETag(value string) string {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return ""
	}
	for i := 1; i < len(value)-1; i++ {
		if c := value[i]; c <= ' ' || c == '"' || c == 0x7f {
			return ""
		}
	}
	return value
}

func (d *Downloader) get(ctx context.Context, address string, headers http.Header, rangeHeader, etag string) (*http.Response, func(), error) {
	reqCtx, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(d.idle, cancel)
	closeRequest := func() { timer.Stop(); cancel() }
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, address, nil)
	if err != nil {
		closeRequest()
		return nil, nil, errors.New("invalid download request")
	}
	req.Header = make(http.Header)
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	for _, name := range []string{"Range", "If-Match", "If-Range", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		req.Header.Del(name)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		closeRequest()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		// net/http errors may include expiring URLs or credentials.
		return nil, nil, errors.New("download request failed or timed out")
	}
	resp.Body = &idleBody{ReadCloser: resp.Body, timer: timer, idle: d.idle}
	return resp, func() { closeRequest(); _ = resp.Body.Close() }, nil
}

type idleBody struct {
	io.ReadCloser
	timer *time.Timer
	idle  time.Duration
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	return n, err
}

func identity(resp *http.Response) bool {
	value := strings.TrimSpace(resp.Header.Get("Content-Encoding"))
	return !resp.Uncompressed && (value == "" || strings.EqualFold(value, "identity"))
}

func contentRange(value string) (start, end, total int64, ok bool) {
	unit, rangeSpec, found := strings.Cut(value, " ")
	if !found || unit != "bytes" {
		return
	}
	bounds, full, found := strings.Cut(rangeSpec, "/")
	if !found {
		return
	}
	first, last, found := strings.Cut(bounds, "-")
	if !found {
		return
	}
	a, startErr := strconv.ParseUint(first, 10, 63)
	b, endErr := strconv.ParseUint(last, 10, 63)
	c, totalErr := strconv.ParseUint(full, 10, 63)
	start, end, total = int64(a), int64(b), int64(c)
	ok = startErr == nil && endErr == nil && totalErr == nil && end >= start && total > end
	return
}

func (d *Downloader) probeCandidates(ctx context.Context, job Request) []candidate {
	out := make([]candidate, 0, len(job.URLs))
	for _, address := range job.URLs {
		if ctx.Err() != nil {
			break
		}
		info := candidate{url: address, size: -1}
		resp, closeResponse, err := d.get(ctx, address, job.Headers, "bytes=0-0", "")
		if err == nil {
			if identity(resp) {
				switch resp.StatusCode {
				case http.StatusPartialContent:
					start, end, total, ok := contentRange(resp.Header.Get("Content-Range"))
					if ok && start == 0 && end == 0 && (resp.ContentLength == 1 || resp.ContentLength == -1) &&
						copyExact(io.Discard, resp.Body, 1) == nil {
						info.size, info.etag, info.ranges = total, strongETag(resp.Header.Get("ETag")), true
					}
				case http.StatusOK:
					info.size, info.etag = resp.ContentLength, strongETag(resp.Header.Get("ETag"))
				}
			}
			closeResponse()
		}
		out = append(out, info)
	}
	return out
}

func compatibleGroups(job Request, candidates []candidate) [][]candidate {
	var groups [][]candidate
	for _, c := range candidates {
		if !c.ranges || c.etag == "" && job.SHA256 == "" {
			continue
		}
		matched := false
		for i, g := range groups {
			if g[0].size == c.size && (job.SHA256 != "" || g[0].etag == c.etag) {
				groups[i] = append(g, c)
				matched = true
				break
			}
		}
		if !matched {
			groups = append(groups, []candidate{c})
		}
	}
	return groups
}

func copyExact(dst io.Writer, src io.Reader, size int64) error {
	if _, err := io.CopyN(dst, src, size); err != nil {
		return err
	}
	// Check that the range did not have an additional unframed byte.
	var tail [1]byte
	n, err := io.ReadFull(src, tail[:])
	if n != 0 {
		return ErrIntegrity
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

type progressWriter struct {
	out      io.Writer
	received int64
	total    int64
	report   func(Progress)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.received += int64(n)
	if n != 0 && w.report != nil {
		w.report(Progress{Received: w.received, Total: w.total})
	}
	return n, err
}

func (d *Downloader) downloadFull(ctx context.Context, job Request, dir *os.Root, candidates []candidate) error {
	// Prefer the advertised stable resource, but still try unprobed URLs
	// because some endpoints only support an ordinary GET.
	return d.retry(ctx, candidates, func(c candidate) error {
		resp, closeResponse, err := d.get(ctx, c.url, job.Headers, "", c.etag)
		if err != nil {
			return err
		}
		defer closeResponse()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("full download HTTP %d", resp.StatusCode)
		}
		if !identity(resp) || resp.Header.Get("Content-Range") != "" ||
			c.etag != "" && strongETag(resp.Header.Get("ETag")) != c.etag {
			return ErrIntegrity
		}
		size := resp.ContentLength
		if c.size >= 0 {
			if size >= 0 && c.size != size {
				return ErrIntegrity
			}
			size = c.size
		}
		file, err := dir.OpenFile("full.part", os.O_CREATE|os.O_TRUNC|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		defer file.Close()
		if size >= 0 {
			if err := checkSpace(file, size); err != nil {
				return err
			}
		}
		reporter := &progressWriter{out: file, total: size, report: job.Progress}
		if job.Progress != nil {
			job.Progress(Progress{Total: size, Baseline: true})
		}
		if size >= 0 {
			err = copyExact(reporter, resp.Body, size)
		} else {
			_, err = io.Copy(reporter, resp.Body)
			size = reporter.received
		}
		if err != nil {
			return err
		}
		return verify(ctx, file, size, job.SHA256)
	})
}

func checkSpace(file *os.File, remaining int64) error {
	var space syscall.Statfs_t
	if err := syscall.Fstatfs(int(file.Fd()), &space); err != nil {
		return err
	}
	blockSize := int64(space.Bsize)
	if remaining <= 0 || blockSize <= 0 {
		return nil
	}
	needed := (remaining-1)/blockSize + 1
	if uint64(needed) > uint64(space.Bavail) {
		return fmt.Errorf("not enough space for download: %w", syscall.ENOSPC)
	}
	return nil
}

func (d *Downloader) retry(ctx context.Context, candidates []candidate, attempt func(candidate) error) error {
	var lastErr error
	sawIgnored := false
	for round := 0; round < d.attempts; round++ {
		for _, c := range candidates {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := attempt(c); err != nil {
				if errors.Is(err, syscall.ENOSPC) {
					return err
				}
				sawIgnored = sawIgnored || errors.Is(err, errRangeIgnored)
				lastErr = err
			} else {
				return nil
			}
		}
		if round == d.attempts-1 {
			break
		}
		timer := time.NewTimer(time.Duration(1<<min(round, 5)) * 100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if sawIgnored {
		return errors.Join(errRangeIgnored, lastErr)
	}
	if lastErr == nil {
		return errors.New("no available download URLs")
	}
	return lastErr
}

const maxChunks = 16384

func chunkSizeFor(total, preferred int64) int64 {
	if total <= 0 {
		return preferred
	}
	minimum := (total-1)/maxChunks + 1
	return max(preferred, minimum)
}
