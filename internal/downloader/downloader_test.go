package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(req *http.Request, status int, body []byte) *http.Response {
	return &http.Response{Request: req, StatusCode: status, Header: make(http.Header),
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

func requestedSpan(req *http.Request) (int, int) {
	value := strings.TrimPrefix(req.Header.Get("Range"), "bytes=")
	a, b, _ := strings.Cut(value, "-")
	start, _ := strconv.Atoi(a)
	end, _ := strconv.Atoi(b)
	return start, end
}

func fixture(req *http.Request, data []byte, etag string) *http.Response {
	if req.Header.Get("Range") == "" {
		resp := response(req, 200, data)
		resp.Header.Set("ETag", etag)
		return resp
	}
	start, end := requestedSpan(req)
	resp := response(req, 206, data[start:end+1])
	resp.Header.Set("ETag", etag)
	resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
	return resp
}

func assertContent(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("destination content matches: %t, error: %v", bytes.Equal(got, want), err)
	}
}

func TestDownloadResumesWithRefreshedURL(t *testing.T) {
	root := t.TempDir()
	data := []byte("abcdefghijkl")
	old := "https://old.example/media?signature=expired"
	fresh := "https://fresh.example/media?signature=new"
	dest := filepath.Join(root, "show", "clip.mp4")
	ctx, cancel := context.WithCancel(context.Background())
	newDownloader := func(transport roundTripFunc) *Downloader {
		return New(root, Options{Client: &http.Client{Transport: transport}, Workers: 1, ChunkSize: 4, Attempts: 1})
	}
	job := Request{ID: "episode/720p", URLs: []string{old}, Destination: "show/clip.mp4",
		Progress: func(p Progress) {
			if p.Received == 4 {
				cancel()
			}
		}}
	d := newDownloader(func(req *http.Request) (*http.Response, error) { return fixture(req, data, `"version"`), nil })
	if err := d.Download(ctx, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("published incomplete file: %v", err)
	}

	state, err := os.ReadFile(filepath.Join(root, "show", ".clip.mp4.biligo-download", "resume.json"))
	if err != nil || strings.Contains(string(state), "signature") {
		t.Fatalf("unsafe or missing resume file: %v", err)
	}

	var receivedRanges []string
	job.URLs = []string{old, fresh}
	job.Progress = func(p Progress) {
		if p.Total != int64(len(data)) || p.Received < 4 {
			t.Errorf("did not resume progress: %+v", p)
		}
	}
	d = newDownloader(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "old.example" {
			return response(req, 403, nil), nil
		}
		receivedRanges = append(receivedRanges, req.Header.Get("Range"))
		if req.Header.Get("Range") != "bytes=0-0" && req.Header.Get("If-Match") != `"version"` {
			t.Errorf("missing conditional range header")
		}
		return fixture(req, data, `"version"`), nil
	})
	if err := d.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if strings.Join(receivedRanges, ",") != "bytes=0-0,bytes=4-7,bytes=8-11" {
		t.Fatalf("refetched completed range: %v", receivedRanges)
	}
	assertContent(t, dest, data)
	if err := d.Download(context.Background(), job); !errors.Is(err, ErrDestinationExists) {
		t.Fatalf("repeat: %v", err)
	}
}

func TestParallelRangesRetryCompatibleMirror(t *testing.T) {
	data := []byte("abcdefghijklmnop")
	root := t.TempDir()
	var active, peak atomic.Int32
	var refused atomic.Bool
	var reused atomic.Bool
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		header := req.Header.Get("Range")
		if header != "bytes=0-0" {
			current := active.Add(1)
			defer active.Add(-1)
			for previous := peak.Load(); current > previous && !peak.CompareAndSwap(previous, current); previous = peak.Load() {
			}
			if header == "bytes=4-7" {
				if req.URL.Host == "expired.example" {
					refused.Store(true)
					return response(req, 416, nil), nil
				}
				reused.Store(true)
			}
			time.Sleep(15 * time.Millisecond)
		}
		return fixture(req, data, `"v1"`), nil
	})
	d := New(root, Options{Client: &http.Client{Transport: transport}, Workers: 3, ChunkSize: 4, Attempts: 1})
	job := Request{ID: "parallel", Destination: "clip.mp4", SHA256: fmt.Sprintf("%x", sha256.Sum256(data)),
		URLs: []string{"https://expired.example/clip", "https://mirror.example/clip"}}
	if err := d.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if peak.Load() < 2 || !refused.Load() || !reused.Load() {
		t.Fatalf("concurrency %d, refused %v, mirror %v", peak.Load(), refused.Load(), reused.Load())
	}
	assertContent(t, filepath.Join(root, "clip.mp4"), data)
}

func TestFullFallbackAndIntegrity(t *testing.T) {
	data := []byte("abcdefghijkl")
	for _, mode := range []string{"no Range", "Range ignored after probe", "missing ETag", "bad Content-Range", "digest mismatch"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			d := New(root, Options{Client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if mode == "no Range" || mode == "Range ignored after probe" && req.Header.Get("Range") != "bytes=0-0" {
					return fixtureWithoutRange(req, data), nil
				}
				etag := `"v1"`
				if mode == "missing ETag" {
					etag = ""
				}
				resp := fixture(req, data, etag)
				if mode == "bad Content-Range" && req.Header.Get("Range") != "bytes=0-0" && req.Header.Get("Range") != "" {
					resp.Header.Set("Content-Range", "bytes 0-1/12")
				}
				return resp, nil
			})}, Workers: 2, ChunkSize: 4, Attempts: 1})
			job := Request{ID: "fallback", URLs: []string{"https://cdn.example/media"}, Destination: "clip.mp4"}
			if mode == "digest mismatch" {
				job.SHA256 = strings.Repeat("0", 64)
			}
			err := d.Download(context.Background(), job)
			path := filepath.Join(root, "clip.mp4")
			if mode == "digest mismatch" {
				if !errors.Is(err, ErrIntegrity) {
					t.Fatalf("wanted integrity failure, got %v", err)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("published corrupt file: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertContent(t, path, data)
		})
	}
}

func fixtureWithoutRange(req *http.Request, data []byte) *http.Response {
	resp := response(req, 200, data)
	resp.Header.Set("ETag", `"v1"`)
	return resp
}

func TestConcurrentDestinationAndTimeout(t *testing.T) {
	root := t.TempDir()
	start := make(chan struct{})
	var once sync.Once
	d := New(root, Options{Attempts: 1, IdleTimeout: 100 * time.Millisecond,
		Client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			once.Do(func() { close(start) })
			<-req.Context().Done()
			return nil, req.Context().Err()
		})}})
	job := Request{ID: "slow", URLs: []string{"https://cdn.example/media"}, Destination: "clip.mp4"}
	first := make(chan error, 1)
	go func() { first <- d.Download(context.Background(), job) }()
	select {
	case <-start:
	case <-time.After(time.Second):
		t.Fatal("probe did not start")
	}
	if err := d.Download(context.Background(), job); !errors.Is(err, ErrInProgress) {
		t.Fatalf("lock: %v", err)
	}
	select {
	case err := <-first:
		if err == nil {
			t.Fatal("expected idle timeout")
		}
	case <-time.After(time.Second):
		t.Fatal("stalled download was not cancelled")
	}
}

func BenchmarkDownloaderRanges(b *testing.B) {
	data := bytes.Repeat([]byte{0x23}, 32<<20)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return fixture(req, data, `"benchmark"`), nil
	})}
	benchmarkRangeTransfer(b, int64(len(data)), "https://cdn.example/media", client)
}

func BenchmarkDownloaderLoopbackRanges(b *testing.B) {
	if os.Getenv("BILIGO_DOWNLOADER_HTTP_TEST") != "1" {
		b.Skip("set BILIGO_DOWNLOADER_HTTP_TEST=1 to open a loopback listener")
	}
	data := bytes.Repeat([]byte{0x23}, 128<<20)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			http.Error(w, "expected a Range request", http.StatusBadRequest)
			return
		}
		w.Header().Set("ETag", `"loopback-benchmark"`)
		http.ServeContent(w, r, "fixture.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer cdn.Close()
	benchmarkRangeTransfer(b, int64(len(data)), cdn.URL, cdn.Client())
}

func benchmarkRangeTransfer(b *testing.B, size int64, url string, client *http.Client) {
	b.Helper()
	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("%d-workers", workers), func(b *testing.B) {
			root := b.TempDir()
			d := New(root, Options{Workers: workers, ChunkSize: 4 << 20, Attempts: 1, Client: client})
			b.SetBytes(size)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				dest := fmt.Sprintf("clip-%d.mp4", i)
				if err := d.Download(context.Background(), Request{ID: "bench", URLs: []string{url}, Destination: dest}); err != nil {
					b.Fatal(err)
				}
				if err := os.Remove(filepath.Join(root, dest)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestResumeRejectsChangedRepresentation(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	old := []byte("abcdefghijkl")
	next := []byte("ZYXWVUTSRQPO")
	job := Request{ID: "episode", URLs: []string{"https://cdn.example/media"}, Destination: "clip.mp4",
		Progress: func(p Progress) {
			if p.Received == 4 {
				cancel()
			}
		}}
	start := New(root, Options{Workers: 1, ChunkSize: 4, Attempts: 1,
		Client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return fixture(req, old, `"old"`), nil
		})}})
	if err := start.Download(ctx, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	var sawFirst bool
	job.Progress = nil
	restart := New(root, Options{Workers: 1, ChunkSize: 4, Attempts: 1,
		Client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			sawFirst = sawFirst || req.Header.Get("Range") == "bytes=0-3"
			return fixture(req, next, `"new"`), nil
		})}})
	if err := restart.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !sawFirst {
		t.Fatal("reused a range from a different representation")
	}
	assertContent(t, filepath.Join(root, "clip.mp4"), next)
}

func TestDownloadOverHTTP(t *testing.T) {
	if os.Getenv("BILIGO_DOWNLOADER_HTTP_TEST") != "1" {
		t.Skip("set BILIGO_DOWNLOADER_HTTP_TEST=1 to open loopback listeners")
	}
	data := []byte("abcdefghijkl")
	var leaks atomic.Bool
	var partial atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range []string{"Cookie", "Authorization", "Referer"} {
			if r.Header.Get(name) != "" {
				leaks.Store(true)
			}
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/clip.mp4", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Range") != "" {
			partial.Add(1)
		}
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer cdn.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdn.URL+"/redirect", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	root := t.TempDir()
	d := New(root, Options{Workers: 2, ChunkSize: 4, Attempts: 1})
	job := Request{ID: "redirect", URLs: []string{origin.URL + "/signed?token=fixture"}, Destination: "clip.mp4",
		Headers: http.Header{"Cookie": {"test=example"}, "Authorization": {"fixture"}, "Referer": {"https://example.test/"}}}
	if err := d.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if leaks.Load() || partial.Load() != 4 {
		t.Fatalf("unexpected redirect behavior: credentials=%v partial=%d", leaks.Load(), partial.Load())
	}
	assertContent(t, filepath.Join(root, "clip.mp4"), data)
}

func TestDownloadRejectsInsufficientSpace(t *testing.T) {
	filesystem := os.Getenv("BILIGO_DOWNLOADER_TEST_FS")
	if filesystem == "" {
		t.Skip("set BILIGO_DOWNLOADER_TEST_FS to a dedicated small filesystem")
	}
	const resourceSize = 128 << 20
	var space syscall.Statfs_t
	if err := syscall.Statfs(filesystem, &space); err != nil {
		t.Fatal(err)
	}
	if space.Bsize <= 0 || uint64(space.Bavail) >= resourceSize/uint64(space.Bsize) {
		t.Fatal("expected a dedicated test filesystem with less than 128 MiB free")
	}
	for _, ranges := range []bool{true, false} {
		t.Run(fmt.Sprintf("ranges=%t", ranges), func(t *testing.T) {
			root, err := os.MkdirTemp(filesystem, "biligo-download-space-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(root) })
			var fullRequests atomic.Int32
			d := New(root, Options{Attempts: 1, ChunkSize: 4 << 20, Client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if span := req.Header.Get("Range"); span != "bytes=0-0" {
					if span != "" {
						return nil, fmt.Errorf("range %s requested after the space check", span)
					}
					fullRequests.Add(1)
				}
				if ranges && req.Header.Get("Range") == "bytes=0-0" {
					res := response(req, http.StatusPartialContent, []byte{0})
					res.Header.Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", resourceSize))
					res.Header.Set("ETag", `"fixture"`)
					return res, nil
				}
				res := response(req, http.StatusOK, nil)
				res.ContentLength = resourceSize
				return res, nil
			})}})
			const dest = "media.mp4"
			err = d.Download(t.Context(), Request{ID: dest, URLs: []string{"https://fixture.example/media"}, Destination: dest})
			if !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("download error = %v, want ENOSPC", err)
			}
			if _, err := os.Stat(filepath.Join(root, dest)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("final media exists after the space check: %v", err)
			}
			if got := fullRequests.Load(); ranges && got != 0 || !ranges && got != 1 {
				t.Fatalf("ordinary GET requests = %d in range mode %t", got, ranges)
			}
		})
	}
}

func TestPerTaskWorkerOverrideKeepsBaseAndControlsRanges(t *testing.T) {
	data := []byte("abcdefghijkl")
	root := t.TempDir()
	for _, workers := range []int{1, 3} {
		t.Run(strconv.Itoa(workers), func(t *testing.T) {
			var active, peak atomic.Int32
			start := make(chan struct{})
			var once sync.Once
			base := New(root, Options{Workers: 2, ChunkSize: 4, Client: &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.Header.Get("Range") != "bytes=0-0" {
						n := active.Add(1)
						defer active.Add(-1)
						for current := peak.Load(); n > current && !peak.CompareAndSwap(current, n); current = peak.Load() {
						}
						if n >= int32(workers) {
							once.Do(func() { close(start) })
						}
						select {
						case <-req.Context().Done():
							return nil, req.Context().Err()
						case <-start:
						}
					}
					return fixture(req, data, `"fixture"`), nil
				}),
			}})
			taskDownloader := base.WithWorkers(workers)
			destination := strconv.Itoa(workers) + ".mp4"
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if err := taskDownloader.Download(ctx, Request{ID: destination, Destination: destination,
				URLs: []string{"https://fixture.test/file"}}); err != nil {
				t.Fatal(err)
			}
			if got := peak.Load(); got != int32(workers) || base.workers != 2 {
				t.Fatalf("active ranges peaked at %d for %d workers, original %d", got, workers, base.workers)
			}
			assertContent(t, filepath.Join(root, destination), data)
		})
	}
}
