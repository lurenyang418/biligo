package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
)

func TestSubmissionDynamicModeUsesFeedAndRecoversSelectedHistory(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var offsets []string
	repeatOffset := false
	s.bili = bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		query := req.URL.Query()
		var body string
		switch req.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/polymer/web-dynamic/v1/feed/space":
			offset := query.Get("offset")
			offsets = append(offsets, offset)
			if query.Get("host_mid") != "42" || query.Get("type") != "video" || query.Get("w_rid") == "" {
				t.Fatalf("invalid dynamic request: %v", query)
			}
			switch offset {
			case "":
				body = `{"code":0,"data":{"has_more":true,"offset":"next+/_=","items":[{"type":"DYNAMIC_TYPE_WORD"}]}}`
			case "next+/_=":
				if repeatOffset {
					body = `{"code":0,"data":{"has_more":true,"offset":"next+/_=","items":[]}}`
					break
				}
				body = fmt.Sprintf(`{"code":0,"data":{"has_more":false,"items":[{"type":"DYNAMIC_TYPE_AV","modules":{
					"module_author":{"pub_ts":"%d"},"module_dynamic":{"major":{"archive":{
						"bvid":"BV1abcdefgh2","title":"new upload","duration_text":"01:12"}}}}}]}}`, time.Now().Add(time.Hour).Unix())
			default:
				t.Fatalf("unexpected dynamic offset: %q", offset)
			}
		case "/x/web-interface/view":
			bvid := query.Get("bvid")
			owner := 42
			if bvid == "BV1abcdefgh4" {
				owner = 99
			}
			body = fmt.Sprintf(`{"code":0,"data":{"aid":3,"bvid":%q,"title":%q,"duration":72,"pubdate":1577836800,
				"owner":{"mid":%d},"pages":[{"cid":123,"page":1,"part":"P1"}]}}`, bvid, bvid, owner)
		default:
			t.Fatalf("unexpected upstream endpoint: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec
	}
	call("POST", "/api/video-sources", `{"source_type":"submission","source_id":"42","name":"uploader","path":"uploads",
		"selected_videos":["BV1abcdefgh3","BV1abcdefgh4"],"min_duration_seconds":60}`)
	claim := func() database.Task {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.SyncSubmissionTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim scan: %v (%v)", job, err)
		}
		return *job
	}
	stale := claim()
	call("PUT", "/api/video-sources/submission/1/download-options", `{"use_dynamic_api":true}`)
	job := claim()
	if job.ID == stale.ID || !errors.Is(db.UpdateTaskProgress(ctx, stale, 0, 1), database.ErrLeaseLost) {
		t.Fatal("previous mode retained an active lease")
	}
	call("PUT", "/api/video-sources/submission/1/download-options", `{"use_dynamic_api":true}`)
	handler := task.SourceSyncHandler(db, s.bili, database.SubmissionKind, true)
	run := func(job database.Task) error {
		return handler(ctx, job, func(done, total int64) error {
			return db.UpdateTaskProgress(ctx, job, done, total)
		})
	}
	if err := run(job); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, job, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	body := call("GET", "/api/videos?submission=1", "").Body.String()
	if !strings.Contains(body, `"total_count":2`) || !strings.Contains(body, "BV1abcdefgh2") ||
		!strings.Contains(body, "BV1abcdefgh3") || strings.Contains(body, "BV1abcdefgh4") {
		t.Fatalf("unexpected uploads: %s", body)
	}
	if len(offsets) != 2 || offsets[0] != "" || offsets[1] != "next+/_=" {
		t.Fatalf("dynamic offsets: %q", offsets)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE video SET deleted=1,valid=0 WHERE bvid='BV1abcdefgh3';
		UPDATE page SET path='uploads/history.mp4',cid=991 WHERE video_id=(SELECT id FROM video WHERE bvid='BV1abcdefgh3')`); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/api/video-sources/submission/1/scan-deleted-once", `{"scan_deleted_videos_once":true}`)
	restore := claim()
	if err := run(restore); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, restore, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	var deleted bool
	var path string
	var cid int64
	err := db.SQL.QueryRowContext(ctx, `SELECT v.deleted,p.path,p.cid FROM video v JOIN page p ON p.video_id=v.id
		WHERE v.bvid='BV1abcdefgh3'`).Scan(&deleted, &path, &cid)
	if err != nil || deleted || path != "uploads/history.mp4" || cid != 991 {
		t.Fatalf("restored history: deleted=%t path=%q cid=%d error=%v", deleted, path, cid, err)
	}
	repeatOffset = true
	call("POST", "/api/task-control/refresh", "")
	if err := run(claim()); !errors.Is(err, bilibili.ErrUpstream) {
		t.Fatalf("repeated cursor result: %v", err)
	}
}

func TestSubmissionSelectionAndRescan(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var details atomic.Int64
	newDate := time.Now().Add(time.Hour).Unix()
	s.bili = bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		query := req.URL.Query()
		var body string
		switch req.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/space/wbi/arc/search":
			if query.Get("mid") != "9007199254741015" || query.Get("order") != "pubdate" || query.Get("w_rid") == "" {
				t.Errorf("invalid upload list request: %v", query)
			}
			if query.Get("keyword") == "history" {
				if query.Get("pn") != "2" || query.Get("ps") != "10" {
					t.Errorf("invalid search page: %v", query)
				}
				body = `{"code":0,"data":{"page":{"count":12},"list":{"vlist":[
					{"bvid":"BV1abcdefgh4","title":"history picked","created":1577836800,"length":"1:01","play":123,"video_review":12}
				]}}}`
			} else if query.Get("pn") == "1" {
				body = fmt.Sprintf(`{"code":0,"data":{"page":{"count":31},"list":{"vlist":[
					{"bvid":"BV1abcdefgh2","title":"new upload","created":%d,"length":"1:01"},
					{"bvid":"BV1abcdefgh3","title":"history unselected","created":1577836900,"length":"2:00"}
				]}}}`, newDate)
			} else {
				body = `{"code":0,"data":{"page":{"count":31},"list":{"vlist":[
					{"bvid":"BV1abcdefgh4","title":"history picked","created":1577836800,"length":"1:01"}
				]}}}`
			}
		case "/x/web-interface/view":
			details.Add(1)
			bvid := query.Get("bvid")
			body = fmt.Sprintf(`{"code":0,"data":{"aid":3,"bvid":%q,"title":%q,"duration":61,"pages":[{"cid":123,"page":1,"part":"P1"}]}}`, bvid, "upload "+bvid)
		default:
			t.Errorf("unexpected upstream route: %s", req.URL.Path)
			body = `{"code":-404}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const source = "/api/video-sources"
	const selection = "/api/video-sources/submission/1/selected-videos"
	const videos = "/api/videos?submission=1"
	if rec := call("GET", "/api/submission/9007199254741015/videos?page=2&page_size=10&keyword=history", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"total":12`) || !strings.Contains(rec.Body.String(), `"duration":61`) ||
		!strings.Contains(rec.Body.String(), `"pubtime":"2020-01-01 08:00:00"`) || !strings.Contains(rec.Body.String(), `"view":123`) {
		t.Fatalf("search and paginate uploads: %d %s", rec.Code, rec.Body)
	}
	payload := `{"source_type":"submission","source_id":"9007199254741015","name":"uploader","path":"uploads","selected_videos":["BV1abcdefgh4","BV1abcdefgh4"],"audio_only":true,"min_duration_seconds":60}`
	if rec := call("POST", source, payload); rec.Code != http.StatusOK {
		t.Fatalf("add submission: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", source, payload); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate uploader: %d %s", rec.Code, rec.Body)
	}
	if rec := call("PUT", selection, `{"selected_videos":["incorrect"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid selection accepted: %d %s", rec.Code, rec.Body)
	}
	done := make(chan struct{})
	worker := task.NewWorker(db, s.logger, map[string]task.Handler{
		database.SyncSubmissionTask: task.SourceSyncHandler(db, s.bili, database.SubmissionKind, true),
	}, task.Options{PollInterval: 5 * time.Millisecond})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitCompleted := func(want int) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			var count int
			if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='completed'", database.SyncSubmissionTask).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		var lastError string
		_ = db.SQL.QueryRow("SELECT last_error FROM task_queue WHERE task_type=? AND last_error<>'' LIMIT 1", database.SyncSubmissionTask).Scan(&lastError)
		t.Fatalf("did not complete %d upload scans: %s", want, lastError)
	}
	waitCompleted(1)
	if rec := call("GET", videos, ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "BV1abcdefgh2") || !strings.Contains(rec.Body.String(), "BV1abcdefgh4") ||
		strings.Contains(rec.Body.String(), "BV1abcdefgh3") || !strings.Contains(rec.Body.String(), `"total_count":2`) {
		t.Fatalf("historical selection and new uploads: %d %s", rec.Code, rec.Body)
	}
	if rec := call("PUT", selection, `{"selected_videos":["BV1abcdefgh3","BV1abcdefgh3"]}`); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"selected_count":1`) {
		t.Fatalf("change selection: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", source, ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"selected_videos":"[\"BV1abcdefgh3\"]"`) {
		t.Fatalf("selection displayed from catalog: %d %s", rec.Code, rec.Body)
	}

	waitCompleted(2)
	if rec := call("GET", videos, ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "BV1abcdefgh3") || !strings.Contains(rec.Body.String(), `"total_count":3`) {
		t.Fatalf("updated historical selection: %d %s", rec.Code, rec.Body)
	}
	var pageID int32
	if err := db.SQL.QueryRow("SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.bvid='BV1abcdefgh3'").Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	page, err := db.DownloadPage(ctx, pageID)
	if err != nil || page.Folder != "uploads" || !page.AudioOnly {
		t.Fatalf("download settings: %+v %v", page, err)
	}
	var downloads int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil {
		t.Fatal(err)
	}
	if rec := call("PUT", "/api/video-sources/submission/1/enabled", `{"enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("disable submission: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", fmt.Sprintf("/api/pages/%d/download", pageID), ""); rec.Code != http.StatusConflict {
		t.Fatalf("disabled source accepted a download: %d %s", rec.Code, rec.Body)
	}
	if downloads != 3 || details.Load() != 3 {
		t.Fatalf("duplicate work or missing downloads: details=%d downloads=%d", details.Load(), downloads)
	}
}
