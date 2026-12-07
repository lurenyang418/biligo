package downloader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"
)

type resumeState struct {
	Version    int       `json:"version"`
	ResourceID string    `json:"resource_id"`
	Size       int64     `json:"size"`
	ChunkSize  int64     `json:"chunk_size"`
	ETag       string    `json:"etag,omitempty"`
	SHA256     string    `json:"sha256,omitempty"`
	Staging    string    `json:"staging"`
	UpdatedAt  time.Time `json:"updated_at"`
	Done       []bool    `json:"done"`
}

func (s *resumeState) bounds(index int) (start, end int64) {
	start = int64(index) * s.ChunkSize
	return start, start + min(s.ChunkSize, s.Size-start) - 1
}

func loadResume(dir *os.Root) (state resumeState) {
	f, err := dir.OpenFile("resume.json", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return state
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil || json.Unmarshal(data, &state) != nil {
		return resumeState{}
	}
	return state
}

func (s *resumeState) matches(job Request, c candidate, preferred int64) bool {
	chunk := chunkSizeFor(c.size, preferred)
	return s.Version == 1 && s.ResourceID == job.ID && s.Size == c.size && s.ChunkSize == chunk &&
		s.Staging == "ranges.part" && s.SHA256 == job.SHA256 && (s.SHA256 != "" || s.ETag == c.etag) &&
		len(s.Done) == int((c.size-1)/chunk+1)
}

func (s *resumeState) save(dir *os.Root) error {
	s.UpdatedAt = time.Now().UTC()
	f, err := dir.OpenFile("resume.new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(s)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err := dir.Rename("resume.new", "resume.json"); err != nil {
		return err
	}
	return syncRoot(dir)
}

func syncRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func discardResume(dir *os.Root) error {
	if err := dir.Remove("resume.json"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncRoot(dir)
}

func (d *Downloader) downloadRanges(ctx context.Context, job Request, dir *os.Root, mirrors []candidate) error {
	first := mirrors[0]
	chunk := chunkSizeFor(first.size, d.chunkSize)
	state := loadResume(dir)
	file, err := dir.OpenFile("ranges.part", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("invalid download staging file")
	}
	if !state.matches(job, first, d.chunkSize) || info.Size() != first.size {
		// Delete the old state before reusing the part file.
		if err := discardResume(dir); err != nil {
			return err
		}
		if err := file.Truncate(0); err != nil {
			return err
		}
		if err := file.Truncate(first.size); err != nil {
			return err
		}
		state = resumeState{Version: 1, ResourceID: job.ID, Size: first.size, ChunkSize: chunk, ETag: first.etag,
			SHA256: job.SHA256, Staging: "ranges.part", Done: make([]bool, (first.size-1)/chunk+1)}
		if err := state.save(dir); err != nil {
			return err
		}
	}
	var received int64
	pending := make(chan int, len(state.Done))
	for i, done := range state.Done {
		start, end := state.bounds(i)
		if done {
			received += end - start + 1
		} else {
			pending <- i
		}
	}
	close(pending)
	// Sparse holes still need to fit on disk. Already allocated blocks do not.
	allocated := int64(0)
	if info, err := file.Stat(); err == nil {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			allocated = stat.Blocks * 512
		}
	}
	if err := checkSpace(file, first.size-allocated); err != nil {
		return err
	}
	if job.Progress != nil {
		job.Progress(Progress{Received: received, Total: state.Size, Baseline: true})
	}

	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workers sync.WaitGroup
	var mu sync.Mutex
	var transferErr error
	for range min(d.workers, len(pending)) {
		workers.Go(func() {
			for i := range pending {
				if workerCtx.Err() != nil {
					return
				}
				start, end := state.bounds(i)
				err := d.retry(workerCtx, mirrors, func(c candidate) error {
					return d.fetchRange(workerCtx, job, file, c, start, end)
				})
				mu.Lock()
				if err == nil {
					err = file.Sync()
					if err == nil {
						state.Done[i] = true
						err = state.save(dir)
					}
					if err == nil {
						received += end - start + 1
						if job.Progress != nil {
							job.Progress(Progress{Received: received, Total: state.Size})
						}
					}
				}
				if err != nil && transferErr == nil {
					transferErr = err
					cancel()
				}
				mu.Unlock()
				if err != nil {
					return
				}
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if transferErr != nil {
		return transferErr
	}
	if err := verify(ctx, file, state.Size, job.SHA256); err != nil {
		if errors.Is(err, ErrIntegrity) {
			return errors.Join(err, discardResume(dir))
		}
		return err
	}
	return nil
}

func (d *Downloader) fetchRange(ctx context.Context, job Request, file *os.File, c candidate, start, end int64) error {
	rangeHeader := fmt.Sprintf("bytes=%d-%d", start, end)
	resp, closeResponse, err := d.get(ctx, c.url, job.Headers, rangeHeader, c.etag)
	if err != nil {
		return err
	}
	defer closeResponse()
	if resp.StatusCode == http.StatusOK {
		return errRangeIgnored
	}
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("range download HTTP %d", resp.StatusCode)
	}
	actualStart, actualEnd, total, ok := contentRange(resp.Header.Get("Content-Range"))
	length := end - start + 1
	if !identity(resp) || !ok || actualStart != start || actualEnd != end || c.size != total ||
		resp.ContentLength != -1 && resp.ContentLength != length ||
		c.etag != "" && strongETag(resp.Header.Get("ETag")) != c.etag {
		return ErrIntegrity
	}
	return copyExact(io.NewOffsetWriter(file, start), resp.Body, length)
}
