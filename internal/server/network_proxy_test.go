package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProxySettingAndConnectivityRequest(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	var addresses []string
	s.proxyProbe = func(_ context.Context, address string) proxyTestResult {
		addresses = append(addresses, address)
		status := http.StatusOK
		return proxyTestResult{Success: true, Status: &status, LatencyMS: 7}
	}
	handler := s.Handler()
	call := func(method, path, token, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s %s = %d: %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	const token = "fixture-token"
	call(http.MethodPost, "/api/proxy/test", "", "{}", http.StatusUnauthorized)
	call(http.MethodPut, "/api/config", token, `{"proxy":"http://user:fixture-password@stored.test:8080"}`, http.StatusOK)
	if body := call(http.MethodGet, "/api/config", token, "", http.StatusOK); !strings.Contains(body, "stored.test:8080") {
		t.Fatal("config editor did not receive saved proxy value")
	}
	result := call(http.MethodPost, "/api/proxy/test", token, `{"proxy":"socks5://temporary.test:1080"}`, http.StatusOK)
	if !strings.Contains(result, `"latency_ms":7`) || !strings.Contains(result, `"success":true`) {
		t.Fatalf("unexpected probe result: %s", result)
	}
	call(http.MethodPost, "/api/proxy/test", token, "{}", http.StatusOK)
	if len(addresses) != 2 || addresses[0] != "socks5://temporary.test:1080" ||
		addresses[1] != "http://user:fixture-password@stored.test:8080" {
		t.Fatal("probe did not use the temporary then the saved configuration")
	}
	result = call(http.MethodPost, "/api/proxy/test", token, `{"proxy":"ftp://user:fixture-password@stored.test"}`, http.StatusBadRequest)
	if strings.Contains(result, "fixture-password") || len(addresses) != 2 {
		t.Fatal("invalid address was probed or exposed")
	}
	call(http.MethodPut, "/api/config", token, `{"proxy":""}`, http.StatusOK)
	call(http.MethodPost, "/api/proxy/test", token, "{}", http.StatusOK)
	if len(addresses) != 3 || addresses[2] != "" {
		t.Fatal("cleared setting still uses the saved proxy")
	}
	var leaked int
	if err := db.SQL.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM config_changes WHERE key_name='proxy'
		AND (old_value LIKE '%fixture-password%' OR new_value LIKE '%fixture-password%')`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("proxy credentials entered the settings audit trail")
	}
}
