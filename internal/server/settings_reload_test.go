package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigReloadValidatesStoredSettingsWithoutExposingValues(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "fixture-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	check := func(method, path, body string, status int, fragments ...string) {
		t.Helper()
		rec := call(method, path, body)
		if rec.Code != status || strings.Contains(rec.Body.String(), "sensitive-fixture") {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
		}
		for _, fragment := range fragments {
			if !strings.Contains(rec.Body.String(), fragment) {
				t.Fatalf("missing %q from %s", fragment, rec.Body.String())
			}
		}
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json)
		VALUES ('interval','"sensitive-fixture"'), ('credential','"sensitive-fixture"'), ('legacy_blob','sensitive-fixture')`); err != nil {
		t.Fatal(err)
	}
	check(http.MethodGet, "/api/config/hot-reload/status", "", http.StatusOK, `"last_reload":null`)
	check(http.MethodPost, "/api/config/validate", "", http.StatusOK,
		`"valid":false`, "interval", "B 站凭证格式无效", "1 个保留配置项")
	check(http.MethodPost, "/api/config/reload", "", http.StatusBadRequest)
	check(http.MethodPost, "/api/reload-config", "", http.StatusBadRequest)
	check(http.MethodGet, "/api/config/hot-reload/status", "", http.StatusOK, `"last_reload":null`)

	s.cfg.ScanIntervalOverride = true
	if err := db.SaveCredential(ctx, nil); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, "/api/config/validate", "", http.StatusOK, `"valid":true`, "BILIGO_FAVORITE_SCAN_INTERVAL")
	check(http.MethodPut, "/api/config/item/interval", `{"value":10}`, http.StatusConflict)
	check(http.MethodPost, "/api/config/batch", `{"items":{"interval":10}}`, http.StatusConflict)
	check(http.MethodPost, "/api/config/reload", "", http.StatusOK, `"reloaded_at":"`)
	check(http.MethodPost, "/api/reload-config", "", http.StatusOK, `"data":true`)
	check(http.MethodGet, "/api/config/hot-reload/status", "", http.StatusOK, `"last_reload":"`)
}
