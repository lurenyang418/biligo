package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFilenamePreviewAndSaveShareValidation(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	call := func(method, path, raw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(raw))
		req.Header.Set("Authorization", "fixture-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const preview = "/api/config/name-preview"
	const config = "/api/config"
	for _, body := range []string{
		`{"video_name":"../escape"}`,
		`{"page_name":"{{#if title}}{{title}}{{/unless}}"}`,
		`{"page_name":"{{title}}/extra"}`,
		`{"time_format":"%Q"}`,
	} {
		if rec := call(http.MethodPost, preview, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid preview = %d %s", rec.Code, rec.Body.String())
		}
		if rec := call(http.MethodPut, config, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid save = %d %s", rec.Code, rec.Body.String())
		}
	}
	settings := `{"video_name":"{{upper_name}}/{{title}}","page_name":"{{pubtime}}-{{truncate bvid 4}}","time_format":"%Y-%m-%d","collection_folder_mode":"unified","collection_unified_name":"S{{season_pad}}E{{episode_pad}}{{#if is_multi_page}}P{{pid_pad}}{{else}}single{{/if}}"}`
	if rec := call(http.MethodPut, config, settings); rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	rec := call(http.MethodPost, preview, `{}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "示例UP主/示例单P视频标题/2026-05-13-BV1s.mp4") ||
		!strings.Contains(rec.Body.String(), "S01E03P01.mp4") {
		t.Fatalf("unexpected preview = %d %s", rec.Code, rec.Body.String())
	}
}
