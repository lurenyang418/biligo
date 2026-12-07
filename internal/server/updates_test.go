package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/updates"
)

func TestImageUpdateStatusRequiresAuthentication(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	s.updates = updates.NewChecker("", "", "", nil)
	handler := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/updates/beta", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated update request returned %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/updates/beta", nil)
	req.Header.Set("Authorization", "fixture-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"update_available":false`) {
		t.Fatalf("disabled update check: %d %s", rec.Code, rec.Body.String())
	}
}
