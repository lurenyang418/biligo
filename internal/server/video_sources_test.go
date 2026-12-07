package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVideoSourcesAuthenticatesAndReturnsEmptyGroupsOnNewDatabase(t *testing.T) {
	s, db := newTestServer(t, "")
	setup := httptest.NewRequest(http.MethodPost, "/api/setup/auth-token", strings.NewReader(`{"auth_token":"secret-token"}`))
	setup.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(setupRec, setup)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("initial setup returned HTTP %d: %s", setupRec.Code, setupRec.Body)
	}
	for _, token := range []string{"", "wrong-token", "secret-token"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/video-sources", nil)
		req.Header.Set("Authorization", token)
		s.Handler().ServeHTTP(rec, req)
		if token != "secret-token" {
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("invalid credentials returned HTTP %d", rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("valid credentials returned HTTP %d: %s", rec.Code, rec.Body)
		}
		var response struct {
			StatusCode int                        `json:"status_code"`
			Data       map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK || len(response.Data) != 6 {
			t.Fatalf("unexpected JSON envelope: %s", rec.Body)
		}
		for _, kind := range []string{"collection", "favorite", "submission", "watch_later", "bangumi", "pugv"} {
			if string(response.Data[kind]) != "[]" {
				t.Fatalf("%s = %s, want []", kind, response.Data[kind])
			}
		}
	}
	createReq := httptest.NewRequest(http.MethodPost, "/api/video-sources", strings.NewReader(`{"source_type":"unknown"}`))
	createReq.Header.Set("Authorization", "secret-token")
	createRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusNotImplemented {
		t.Fatalf("source creation returned HTTP %d: %s", createRec.Code, createRec.Body)
	}

	if _, err := db.SQL.Exec("CREATE TABLE favorite (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/video-sources", nil)
	req.Header.Set("Authorization", "secret-token")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("partial schema returned HTTP %d: %s", rec.Code, rec.Body)
	}
}
