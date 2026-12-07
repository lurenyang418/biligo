package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRequestRateReadsLegacyAndSavesSettings(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json) VALUES
		('concurrent_limit','{"video":2,"rate_limit":{"limit":6,"duration":900}}')`); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	call := func(method, body string, code int, fragments ...string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/config", strings.NewReader(body))
		req.Header.Set("Authorization", "fixture-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("config response %d: %s", rec.Code, rec.Body)
		}
		for _, fragment := range fragments {
			if !strings.Contains(rec.Body.String(), fragment) {
				t.Fatalf("missing %s in %s", fragment, rec.Body)
			}
		}
	}
	call(http.MethodGet, "", http.StatusOK, `"rate_limit":6`, `"rate_duration":900`)
	if _, err := db.SQL.ExecContext(ctx, `UPDATE config_items SET value_json='{"rate_limit":null}' WHERE key_name='concurrent_limit'`); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, "", http.StatusOK, `"rate_limit":0`)
	call(http.MethodPut, `{"rate_limit":2,"rate_duration":300}`, http.StatusOK, `"success":true`)
	call(http.MethodGet, "", http.StatusOK, `"rate_limit":2`, `"rate_duration":300`)
	call(http.MethodPut, `{"rate_limit":0,"rate_duration":99}`, http.StatusBadRequest)
	rate, err := db.BiliRequestRate(ctx)
	if err != nil || rate.Limit != 2 || rate.Window != 300*time.Millisecond {
		t.Fatalf("invalid batch changed limits: %+v %v", rate, err)
	}
	call(http.MethodPut, `{"rate_limit":0}`, http.StatusOK)
	call(http.MethodGet, "", http.StatusOK, `"rate_limit":0`, `"rate_duration":300`)
}
