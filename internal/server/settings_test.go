package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAggregateSettingsRoundTripAndRejectsUnsupportedChanges(t *testing.T) {
	s, db := newTestServer(t, "config-token")
	if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO config_items(key_name,value_json) VALUES
		('credential','{"sessdata":"secret-fixture"}'),('video_name','"{{title}}"')`); err != nil {
		t.Fatal(err)
	}
	call := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/config", strings.NewReader(body))
		req.Header.Set("Authorization", "config-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call(http.MethodPut, `{"interval":0,"scan_deleted_videos":true,"favorite_quick_subscribe_path":"favorites/{{name}}",
		"submission_scan_batch_size":3,"submission_adaptive_scan":true,"submission_adaptive_max_hours":72,
		"danmaku_update_enabled":true,"danmaku_update_fresh_days":4,"danmaku_update_fresh_interval_hours":10}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update configuration = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPut, `{"danmaku_update_mature_days":2}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid danmaku phase order = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPut, `{"interval":20,"parallel_download_use_aria2":true}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("unsupported configuration = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "secret-fixture") {
		t.Fatalf("read configuration = %d %s", rec.Code, rec.Body.String())
	}
	for _, field := range []string{
		`"interval":0`, `"scan_deleted_videos":true`, `"favorite_quick_subscribe_path":"favorites/{{name}}"`, `"video_name":"{{title}}"`,
		`"submission_scan_batch_size":3`, `"submission_adaptive_scan":true`, `"submission_adaptive_max_hours":72`,
		`"danmaku_update_enabled":true`, `"danmaku_update_fresh_days":4`, `"danmaku_update_fresh_interval_hours":10`,
		`"danmaku_update_mature_days":30`,
	} {
		if !strings.Contains(rec.Body.String(), field) {
			t.Fatalf("missing %s from %s", field, rec.Body.String())
		}
	}
}
