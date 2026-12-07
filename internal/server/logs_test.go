package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogHistoryIncludesStructuredAttributesAndRedactsSecrets(t *testing.T) {
	s, _ := newTestServer(t, "log-token")
	s.logger.Info("first log", "task_type", "sync_favorite", "auth_token", "sensitive-fixture")
	s.logger.Warn("warning")
	s.logger.Info("last log")
	req := httptest.NewRequest(http.MethodGet, "/api/logs?level=info&limit=1&page=2", nil)
	req.Header.Set("Authorization", "log-token")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":2`) ||
		!strings.Contains(rec.Body.String(), "first log task_type=sync_favorite auth_token=[redacted]") ||
		strings.Contains(rec.Body.String(), "sensitive-fixture") ||
		strings.Contains(rec.Body.String(), "last log") {
		t.Fatalf("unexpected log history: %d %s", rec.Code, rec.Body.String())
	}
}

type logStreamRecorder struct {
	*httptest.ResponseRecorder
	events chan string
}

func (r *logStreamRecorder) Flush() {
	r.ResponseRecorder.Flush()
	r.events <- r.Body.String()
}

func TestLogStreamAcceptsQueryTokenAndSendsNewEvents(t *testing.T) {
	s, _ := newTestServer(t, "log-token")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream?token=log-token&level=warn", nil).WithContext(ctx)
	rec := &logStreamRecorder{ResponseRecorder: httptest.NewRecorder(), events: make(chan string, 8)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Handler().ServeHTTP(rec, req)
	}()
	next := func() string {
		t.Helper()
		select {
		case output := <-rec.events:
			return output
		case <-time.After(time.Second):
			t.Fatal("log stream did not flush")
			return ""
		}
	}
	if output := next(); !strings.Contains(output, "event: ready") {
		t.Fatalf("bad initial stream response: %q", output)
	}
	s.logger.Info("excluded")
	s.logger.Warn("visible")
	if output := next(); !strings.Contains(output, "event: log") || !strings.Contains(output, "visible") ||
		strings.Contains(output, "excluded") {
		t.Fatalf("bad log event: %q", output)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("log stream did not stop after disconnect")
	}
}

func TestLegacyLogArchivesAreConfinedToLogDirectory(t *testing.T) {
	s, _ := newTestServer(t, "log-token")
	s.cfg.DataDir = t.TempDir()
	dir := filepath.Join(s.cfg.DataDir, "logs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	valid := "logs-info-20261203-190000.csv"
	if err := os.WriteFile(filepath.Join(dir, valid), []byte("timestamp,level,message\nfixture,info,row\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := "logs-info-20261203-200000.csv"
	if err := os.Symlink(valid, filepath.Join(dir, link)); err != nil {
		t.Fatal(err)
	}
	call := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "log-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call("/api/logs/files")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), valid) || strings.Contains(rec.Body.String(), link) {
		t.Fatalf("archive listing = %d %s", rec.Code, rec.Body.String())
	}
	rec = call("/api/logs/download?level=info")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fixture,info,row") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), valid) {
		t.Fatalf("archive download = %d %s", rec.Code, rec.Body.String())
	}
	for path, want := range map[string]int{
		"/api/logs/download?file=" + link:               http.StatusNotFound,
		"/api/logs/download?file=..%2F" + valid:         http.StatusBadRequest,
		"/api/logs/download?file=logs-info-missing.csv": http.StatusNotFound,
	} {
		if rec := call(path); rec.Code != want {
			t.Fatalf("%s = %d want %d", path, rec.Code, want)
		}
	}
}
