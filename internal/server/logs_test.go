package server

import (
	"context"
	"net/http"
	"net/http/httptest"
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
