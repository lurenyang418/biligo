package server

import (
	"context"
	"encoding/json"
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

func TestFavoriteSourceThroughWorkerToVideoAPI(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var detailCalls atomic.Int64
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Path {
		case "/x/v3/fav/resource/list":
			if r.URL.Query().Get("media_id") != "9007199254740995" {
				t.Error("favorite ID was truncated")
			}
			if r.URL.Query().Get("pn") == "1" {
				body = `{"code":0,"data":{"has_more":true,"medias":[{"type":2,"bvid":"BV1abcdefgh2","title":"fixture","fav_time":1795680000},{"type":2,"bvid":"BV1abcdefgh4","title":"blocked"},{"type":21}]}}`
			} else {
				body = `{"code":0,"data":{"has_more":false,"medias":[{"type":2,"bvid":"BV1abcdefgh3","fav_time":1795679000}]}}`
			}
		case "/x/web-interface/view":
			detailCalls.Add(1)
			if r.URL.Query().Get("bvid") == "BV1abcdefgh2" {
				body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","title":"fixture one","owner":{"name":"uploader"},"pages":[{"cid":42,"page":1,"part":"P1","dimension":{"height":1080}}]}}`
			} else {
				body = `{"code":0,"data":{"aid":4,"bvid":"BV1abcdefgh3","title":"fixture two","is_upower_exclusive":true,"pages":[]}}`
			}
		case "/x/player/pagelist":
			body = `{"code":0,"data":[{"cid":43,"page":1,"part":"P2"}]}`
		default:
			t.Errorf("unexpected upstream route: %s", r.URL.Path)
			body = `{"code":-404}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "secret-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := call("POST", "/api/video-sources", `{"source_type":"favorite","source_id":"3","name":"invalid","path":"../escape"}`); rec.Code != 400 {
		t.Fatalf("unsafe path was accepted: %s", rec.Body)
	}
	payload := `{"source_type":"favorite","source_id":"9007199254740995","name":"fixture","path":"favorites","download_charge_videos":false,"blacklist_keywords":["blocked"]}`
	if rec := call("POST", "/api/validate-regex", `{"pattern":"["}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"valid":false`) {
		t.Fatalf("invalid regex response: %d %s", rec.Code, rec.Body)
	}
	rec := call("POST", "/api/video-sources", payload)
	var envelope struct {
		Data struct {
			ID int32 `json:"source_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); rec.Code != 200 || err != nil || envelope.Data.ID != 1 {
		t.Fatalf("create favorite: %d %s (%v)", rec.Code, rec.Body, err)
	}
	if rec := call("POST", "/api/video-sources", payload); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate favorite: %d %s", rec.Code, rec.Body)
	}
	done := make(chan struct{})
	worker := task.NewWorker(db, s.logger, map[string]task.Handler{
		database.SyncFavoriteTask: task.SourceSyncHandler(db, s.bili, database.FavoriteKind, true),
	}, task.Options{PollInterval: 5 * time.Millisecond})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitCompleted := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var completed int
			if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='completed'", database.SyncFavoriteTask).Scan(&completed); err != nil {
				t.Fatal(err)
			}
			if completed == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("worker did not complete favorite scan")
	}
	waitCompleted(1)
	rec = call("GET", "/api/videos?favorite=1&resolution=1080", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total_count":1`) || !strings.Contains(rec.Body.String(), "fixture one") {
		t.Fatalf("synced videos: %d %s", rec.Code, rec.Body)
	}
	rec = call("GET", "/api/videos/1", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"P1"`) {
		t.Fatalf("synced detail: %d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", "/api/task-control/refresh", ""); rec.Code != 200 {
		t.Fatalf("refresh: %s", rec.Body)
	}
	waitCompleted(2)
	var videos, pages int
	if err := db.SQL.QueryRow("SELECT count(*) FROM video").Scan(&videos); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRow("SELECT count(*) FROM page").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if videos != 2 || pages != 2 || detailCalls.Load() != 2 {
		t.Fatalf("duplicate work: %d videos, %d pages, %d upstream details", videos, pages, detailCalls.Load())
	}
	var downloads int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != 1 {
		t.Fatalf("automatic download did not apply filters or deduplication: %d %v", downloads, err)
	}
	if rec := call("POST", "/api/task-control/pause", ""); rec.Code != 200 {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/task-control/status", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"is_paused":true`) {
		t.Fatalf("paused status: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/task-control/resume", ""); rec.Code != 200 {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	if rec := call("PUT", "/api/video-sources/favorite/1/enabled", `{"enabled":false}`); rec.Code != 200 {
		t.Fatalf("disable favorite: %d %s", rec.Code, rec.Body)
	}

	for _, feed := range []struct{ path, event, data string }{
		{"/api/videos/live?token=secret-token&favorite=1", "videos", "fixture one"},
		{"/api/video-sources/live?token=secret-token", "sources", `"latest_row_at":`},
	} {
		feedCtx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
		request := httptest.NewRequest(http.MethodGet, feed.path, nil).WithContext(feedCtx)
		recorder := httptest.NewRecorder()
		s.Handler().ServeHTTP(recorder, request)
		stop()
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "event: "+feed.event+"\n") ||
			!strings.Contains(recorder.Body.String(), feed.data) {
			t.Fatalf("invalid live %s feed: %d %s", feed.event, recorder.Code, recorder.Body)
		}
	}
}

func TestWatchLaterSourceSyncAndDownloadQueue(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var scans, details atomic.Int64
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/x/v2/history/toview":
			cookie, err := r.Cookie("SESSDATA")
			if err != nil || cookie.Value != "session-fixture" {
				t.Error("watch-later request missing session")
			}
			body = `{"code":0,"data":{"list":[
				{"bvid":"BV1abcdefgh2","title":"watch item","duration":"1:01","add_at":1795680000,"state":0},
				{"bvid":"BV1abcdefgh3","title":"short item","duration":30,"add_at":1795680100,"state":0},
				{"title":"invalid item","duration":100,"state":-1}]}}`
			if scans.Add(1) == 3 {
				body = `{"code":0,"data":{"list":null}}`
			}
		case "/x/web-interface/view":
			details.Add(1)
			if r.URL.Query().Get("bvid") != "BV1abcdefgh2" {
				t.Error("filtered item reached detail endpoint")
			}
			body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","title":"watch item","pages":[{"cid":42,"page":1,"part":"P1"}]}}`
		default:
			t.Errorf("unexpected upstream route: %s", r.URL.Path)
			body = `{"code":-404}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	payload := `{"source_type":"watch_later","path":"later","min_duration_seconds":60,"audio_only":true,"flat_folder":true}`
	if rec := call("POST", "/api/video-sources", payload); rec.Code != http.StatusBadRequest {
		t.Fatalf("creation without credentials: %d %s", rec.Code, rec.Body)
	}
	if err := db.SaveCredential(ctx, &bilibili.Credential{
		Sessdata: "session-fixture", BiliJCT: "csrf-fixture", Buvid3: "browser-fixture", DedeUserID: "1",
	}); err != nil {
		t.Fatal(err)
	}
	if rec := call("POST", "/api/video-sources", payload); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source_id":1`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/video-sources", payload); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/video-sources/watch_later/1/keyword-filters", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"min_duration_seconds":60`) {
		t.Fatalf("read filters: %d %s", rec.Code, rec.Body)
	}
	done := make(chan struct{})
	worker := task.NewWorker(db, s.logger, map[string]task.Handler{
		database.SyncWatchLaterTask: task.SourceSyncHandler(db, s.bili, database.WatchLaterKind, true),
	}, task.Options{PollInterval: 5 * time.Millisecond})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitCompleted := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var completed int64
			err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='completed'", database.SyncWatchLaterTask).Scan(&completed)
			if err != nil {
				t.Fatal(err)
			}
			if scans.Load() == want && completed == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		var lastError string
		_ = db.SQL.QueryRow("SELECT last_error FROM task_queue WHERE task_type=? ORDER BY id DESC LIMIT 1", database.SyncWatchLaterTask).Scan(&lastError)
		t.Fatalf("watch-later scan %d did not complete after %d requests: %s", want, scans.Load(), lastError)
	}
	waitCompleted(1)
	for i := int64(2); i <= 3; i++ {
		if rec := call("POST", "/api/task-control/refresh", ""); rec.Code != http.StatusOK {
			t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
		}
		waitCompleted(i)
	}
	if rec := call("GET", "/api/videos?watch_later=1", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"total_count":1`) || !strings.Contains(rec.Body.String(), "watch item") {
		t.Fatalf("catalog: %d %s", rec.Code, rec.Body)
	}
	if details.Load() != 1 {
		t.Fatalf("unexpected detail requests: %d", details.Load())
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil || page.Folder != "later" || !page.AudioOnly || !page.Flat {
		t.Fatalf("page uses incorrect source settings: %+v (%v)", page, err)
	}
	var taskID string
	if err := db.SQL.QueryRow("SELECT public_id FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if rec := call("POST", "/api/pages/1/download", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"task_id":"`+taskID+`"`) {
		t.Fatalf("manual queue deduplication: %d %s", rec.Code, rec.Body)
	}
	if rec := call("PUT", "/api/video-sources/watch_later/1/enabled", `{"enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/pages/1/download", ""); rec.Code != http.StatusConflict {
		t.Fatalf("disabled source accepted a download: %d %s", rec.Code, rec.Body)
	}
}
