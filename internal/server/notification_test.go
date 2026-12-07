package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNotificationConfigAndTemporaryTestDelivery(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	requests := make(chan map[string]string, 2)
	s.notifications.Transport = upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var message map[string]string
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			return nil, err
		}
		message["authorization"] = r.Header.Get("Authorization")
		requests <- message
		return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	handler := s.Handler()
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const settings = "/api/config/notification"
	const status = "/api/notification/status"
	const send = "/api/notification/test"
	const token = "fixture-token"
	check := func(method, path, body string, code int, expected string) *httptest.ResponseRecorder {
		t.Helper()
		rec := call(method, path, token, body)
		if rec.Code != code || !strings.Contains(rec.Body.String(), expected) {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body.String())
		}
		return rec
	}

	if rec := call(http.MethodGet, settings, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated config returned %d", rec.Code)
	}
	if rec := call(http.MethodPost, send, "", "{}"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated send returned %d", rec.Code)
	}
	check(http.MethodGet, status, "", http.StatusOK, `"configured":false`)
	body := `{"active_channel":"webhook","webhook_url":"https://fixture.test","webhook_bearer_token":"fixture-bearer","enable_scan_notifications":true}`
	check(http.MethodPost, settings, body, http.StatusOK, "推送配置更新成功")
	check(http.MethodPost, settings, `{"webhook_custom_headers":"[]"}`, http.StatusBadRequest, "JSON 对象")
	check(http.MethodPost, settings, `{"notification_min_videos":10}`, http.StatusOK, "推送配置更新成功")
	rec := check(http.MethodGet, settings, "", http.StatusOK, `"notification_min_videos":10`)
	if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "fixture-bearer") {
		t.Fatal("authenticated notification editor did not get non-cacheable settings")
	}
	check(http.MethodGet, status, "", http.StatusOK, `"configured":true`)
	check(http.MethodPost, send, `{"custom_message":"试一试","webhook_bearer_token":"temporary"}`, http.StatusOK, `"success":true`)
	select {
	case got := <-requests:
		if got["authorization"] != "Bearer temporary" || got["event"] != "custom_test_notification" ||
			got["content"] != "试一试" || got["source"] != "biligo" {
			t.Fatalf("unexpected webhook request: %v", got)
		}
	default:
		t.Fatal("no webhook sent")
	}
	check(http.MethodGet, settings, "", http.StatusOK, `"webhook_bearer_token":"fixture-bearer"`)
	if changes, err := db.SettingHistory(t.Context(), "notification", 10); err != nil || len(changes) != 2 ||
		changes[0].New != `"[redacted]"` || changes[0].Old == nil || *changes[0].Old != `"[redacted]"` {
		t.Fatal("notification changes did not preserve a redacted audit history")
	}
}
