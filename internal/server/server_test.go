package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"biligo/internal/config"
	"biligo/internal/database"
)

func newTestServer(t *testing.T, token string) (*Server, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.InitializeEmptyDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if token != "" {
		if _, err := db.SetInitialAuthToken(context.Background(), token); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Config{Address: ":0", DBPath: "test.sqlite", MediaDir: t.TempDir()}
	if err := db.InitializeTaskQueue(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return s, db
}

func TestAPIAuthenticationAndEventSourceToken(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	for _, tc := range []struct {
		name   string
		path   string
		header string
		want   int
	}{
		{name: "missing", path: "/api/not-implemented", want: http.StatusUnauthorized},
		{name: "header", path: "/api/not-implemented", header: "secret-token", want: http.StatusNotFound},
		{name: "bad event token", path: "/api/logs/stream?token=wrong", want: http.StatusUnauthorized},
		{name: "setup public", path: "/api/setup/check", want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestPlayInfoRouteReturnsNotFoundForMissingVideo(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	req := httptest.NewRequest(http.MethodGet, "/api/videos/42/play-info", nil)
	req.Header.Set("Authorization", "secret-token")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestUnknownAPIIsJSONAndSPAPathFallsBack(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	s.assets = fstest.MapFS{}
	apiReq := httptest.NewRequest(http.MethodGet, "/api/unknown", nil)
	apiReq.Header.Set("Authorization", "secret-token")
	apiRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusNotFound || !strings.Contains(apiRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown API response = %d %q", apiRec.Code, apiRec.Header().Get("Content-Type"))
	}

	pageRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(pageRec, httptest.NewRequest(http.MethodGet, "/video/123", nil))
	if pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Body.String(), "biligo frontend build is not available") {
		t.Fatalf("SPA fallback response = %d headers=%v body=%q", pageRec.Code, pageRec.Header(), pageRec.Body.String())
	}

	s.assets = fstest.MapFS{"index.html": {Data: []byte("<html>the app</html>")}}
	pageRec = httptest.NewRecorder()
	s.Handler().ServeHTTP(pageRec, httptest.NewRequest(http.MethodGet, "/video/123", nil))
	if pageRec.Code != http.StatusOK || pageRec.Body.String() != "<html>the app</html>" {
		t.Fatalf("built SPA fallback response = %d body=%q", pageRec.Code, pageRec.Body.String())
	}
}

func TestEmbeddedFrontend(t *testing.T) {
	if os.Getenv("BILIGO_VERIFY_WEB") != "1" {
		t.Skip("set BILIGO_VERIFY_WEB=1 after building the frontend")
	}
	s, _ := newTestServer(t, "secret-token")
	for url, want := range map[string]string{
		"/":           "/assets/",
		"/videos":     "/assets/",
		"/video/123":  "/assets/",
		"/index.html": "/assets/",
	} {
		t.Run(url, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("expected embedded resource %s containing %q, got HTTP %d", url, want, rec.Code)
			}
		})
	}
}

func TestSetupTokenIsStoredAndReported(t *testing.T) {
	s, _ := newTestServer(t, "")
	setupReq := httptest.NewRequest(http.MethodPost, "/api/setup/auth-token", strings.NewReader(`{"auth_token":"secret"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("setup status = %d, body=%s", setupRec.Code, setupRec.Body.String())
	}

	checkRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(checkRec, httptest.NewRequest(http.MethodGet, "/api/setup/check", nil))
	body := checkRec.Body.String()
	for _, expected := range []string{`"needs_setup":false`, `"has_auth_token":true`, `"has_credential":false`} {
		if !strings.Contains(body, expected) {
			t.Fatalf("setup check body %q missing %q", body, expected)
		}
	}
}

func TestCORSPreflightRunsBeforeAuthentication(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	req := httptest.NewRequest(http.MethodOptions, "/api/not-implemented", nil)
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("missing CORS header: %v", rec.Header())
	}
}
