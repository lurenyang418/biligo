package downloader

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

const processChunkSize = 4 << 20

func TestDownloaderChildProcess(t *testing.T) {
	root := os.Getenv("BILIGO_DOWNLOAD_PROCESS_ROOT")
	if root == "" {
		t.Skip("invoked by the process recovery test")
	}
	d := New(root, Options{Workers: 1, ChunkSize: processChunkSize, Attempts: 1})
	job := Request{ID: "stable-episode", URLs: []string{os.Getenv("BILIGO_DOWNLOAD_PROCESS_URL")}, Destination: "clip.mp4"}
	if os.Getenv("BILIGO_DOWNLOAD_PROCESS_PAUSE") == "1" {
		job.Progress = func(p Progress) {
			if !p.Baseline && p.Received == processChunkSize {
				fmt.Println("first range committed")
				time.Sleep(time.Minute)
			}
		}
	}
	if err := d.Download(t.Context(), job); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadResumesAfterProcessKill(t *testing.T) {
	if os.Getenv("BILIGO_DOWNLOADER_HTTP_TEST") != "1" {
		t.Skip("set BILIGO_DOWNLOADER_HTTP_TEST=1 to open a loopback listener")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	data := bytes.Repeat([]byte("download-process-fixture"), 1<<20)
	var lock sync.Mutex
	var freshRanges []string
	var expired bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		stale := expired && r.URL.Query().Get("version") == "old"
		if r.URL.Query().Get("version") == "fresh" {
			freshRanges = append(freshRanges, r.Header.Get("Range"))
		}
		lock.Unlock()
		if stale {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("ETag", `"stable-media"`)
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := func(url string, pause bool) *exec.Cmd {
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestDownloaderChildProcess$")
		cmd.Env = append(os.Environ(), "BILIGO_DOWNLOAD_PROCESS_ROOT="+root,
			"BILIGO_DOWNLOAD_PROCESS_URL="+url, fmt.Sprintf("BILIGO_DOWNLOAD_PROCESS_PAUSE=%d", boolInt(pause)))
		return cmd
	}
	first := child(server.URL+"?version=old", true)
	var stderr bytes.Buffer
	first.Stderr = &stderr
	output, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Process.Kill() })
	marker := make(chan string, 1)
	go func() {
		reader := bufio.NewScanner(output)
		if reader.Scan() {
			marker <- reader.Text()
		} else {
			marker <- ""
		}
	}()
	select {
	case line := <-marker:
		if line != "first range committed" {
			_ = first.Process.Kill()
			_ = first.Wait()
			t.Fatalf("unexpected child output %q: %s", line, stderr.String())
		}
	case <-ctx.Done():
		_ = first.Process.Kill()
		_ = first.Wait()
		t.Fatal("child failed to commit a range before the deadline")
	}
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := first.Wait(); !errors.As(err, &exit) {
		t.Fatalf("expected the first child to be killed: %v", err)
	}
	if state, ok := exit.Sys().(syscall.WaitStatus); !ok || !state.Signaled() || state.Signal() != syscall.SIGKILL {
		t.Fatalf("unexpected exit state: %v", exit)
	}
	if _, err := os.Stat(filepath.Join(root, "clip.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial download was published: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".clip.mp4.biligo-download", "resume.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved resumeState
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved.Done) == 0 || !saved.Done[0] {
		t.Fatalf("first range was not persisted: %s (%v)", raw, err)
	}
	lock.Lock()
	expired = true
	lock.Unlock()
	restarted := child(server.URL+"?version=fresh", false)
	if output, err := restarted.CombinedOutput(); err != nil {
		t.Fatalf("resumed child: %v\n%s", err, output)
	}
	assertContent(t, filepath.Join(root, "clip.mp4"), data)
	lock.Lock()
	got := slices.Clone(freshRanges)
	lock.Unlock()
	want := []string{"bytes=0-0"}
	for start := processChunkSize; start < len(data); start += processChunkSize {
		want = append(want, fmt.Sprintf("bytes=%d-%d", start, min(start+processChunkSize, len(data))-1))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("resumed ranges = %v, want %v", got, want)
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
