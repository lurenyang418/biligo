package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
)

func TestAggregateCollectionsUseRemoteSeasonsAndFlattenPages(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	s.bili = bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		var body string
		switch req.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/polymer/web-space/seasons_series_list":
			if q.Get("mid") != "15" {
				t.Fatalf("wrong uploader: %v", q)
			}
			body = `{"code":0,"data":{"page":{"total":3},"items_lists":{"seasons_list":[
				{"meta":{"season_id":4001}},{"meta":{"season_id":4002}}
			],"series_list":[{"meta":{"series_id":5001}}]}}}`
		case "/x/polymer/web-space/seasons_archives_list":
			if q.Get("season_id") != "4002" || q.Has("sort_reverse") {
				t.Fatalf("wrong default season order: %v", q)
			}
			if q.Get("page_num") == "1" {
				body = `{"code":0,"data":{"page":{"page_num":1,"page_size":1,"total":2},"archives":[
					{"bvid":"BV1abcdefgh2","title":"Later","pubdate":1750}]}}`
			} else {
				body = `{"code":0,"data":{"page":{"page_num":2,"page_size":1,"total":2},"archives":[
					{"bvid":"BV1abcdefgh3","title":"Earlier","pubdate":1500}]}}`
			}
		case "/x/series/archives":
			if q.Get("series_id") != "5001" || q.Get("sort") != "asc" {
				t.Fatalf("wrong series order: %v", q)
			}
			body = `{"code":0,"data":{"page":{"num":1,"size":30,"total":1},"archives":[
				{"bvid":"BV1abcdefgh4","title":"Series","pubdate":1800}]}}`
		case "/x/web-interface/view":
			bvid := q.Get("bvid")
			pages := `{"cid":42,"page":1,"part":"P1"}`
			if bvid == "BV1abcdefgh3" {
				pages += `,{"cid":43,"page":2,"part":"P2"}`
			}
			body = fmt.Sprintf(`{"code":0,"data":{"aid":4,"bvid":%q,"title":%q,"owner":{"mid":15,"name":"UP/主"},"pages":[%s]}}`, bvid, bvid, pages)
		default:
			t.Fatalf("unexpected endpoint %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, body string) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "secret-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	call("POST", "/api/video-sources", `{"source_type":"collection","up_id":"15","source_id":"4002",
		"name":"Season title","path":"library","collection_aggregate_enabled":true}`)
	call("POST", "/api/video-sources", `{"source_type":"collection","collection_type":"series","up_id":"15","source_id":"5001",
		"name":"Series title","path":"library"}`)
	call("PUT", "/api/video-sources/collection/2/download-options", `{"collection_aggregate_enabled":true}`)
	handler := task.SourceSyncHandler(db, s.bili, database.CollectionKind, true)
	for range 2 {
		job, err := db.ClaimTask(ctx, []string{database.SyncCollectionTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim collection: %v (%v)", job, err)
		}
		if err := handler(ctx, *job, func(done, total int64) error { return db.UpdateTaskProgress(ctx, *job, done, total) }); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	body := call("GET", "/api/video-sources", "")
	if !strings.Contains(body, `"collection_aggregate_season_number":2`) || !strings.Contains(body, `"collection_aggregate_season_number":3`) {
		t.Fatalf("aggregate seasons absent: %s", body)
	}
	call("PUT", "/api/config", `{"collection_unified_name":"S{{season_pad}}E{{episode_pad}}"}`)
	settings, err := db.NamingSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		bvid string
		pid  int
		want string
	}{
		{"BV1abcdefgh3", 1, "Season 02/S02E01.mp4"},
		{"BV1abcdefgh3", 2, "Season 02/S02E02.mp4"},
		{"BV1abcdefgh2", 1, "Season 02/S02E03.mp4"},
		{"BV1abcdefgh4", 1, "Season 03/S03E01.mp4"},
	} {
		var id int32
		if err := db.SQL.QueryRowContext(ctx, `SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.bvid=? AND p.pid=?`, tc.bvid, tc.pid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		page, err := db.DownloadPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := db.NamingMedia(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		result, err := settings.ResolveLayout(page.Folder, meta, ".mp4")
		want := filepath.Join("library", "UP_主", "UP_主合集", filepath.FromSlash(tc.want))
		if err != nil || result.Path != want || result.SeriesDir != filepath.Join("library", "UP_主", "UP_主合集") {
			t.Fatalf("path for %s P%d: %+v, want %s (%v)", tc.bvid, tc.pid, result, want, err)
		}
	}
	var downloads int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != 4 {
		t.Fatalf("aggregate downloads: %d (%v)", downloads, err)
	}
}

func TestCollectionsDiscoveryAndScan(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCredential(ctx, &bilibili.Credential{
		Sessdata: "session-fixture", BiliJCT: "csrf-fixture", Buvid3: "browser-fixture", DedeUserID: "15",
	}); err != nil {
		t.Fatal(err)
	}
	var seasonPages, seriesPages, details, signed atomic.Int64
	s.bili = bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		query := req.URL.Query()
		var body string
		switch req.URL.Path {
		case "/x/polymer/web-space/seasons_series_list":
			if query.Get("mid") != "15" || query.Get("page_size") != "1" {
				t.Errorf("unexpected source listing query: %v", query)
			}
			if query.Get("page_num") == "1" {
				body = `{"code":0,"data":{"page":{"total":2},"items_lists":{"seasons_list":[{"meta":{"season_id":4001,"name":"fixture season","square_cover":"season-cover"}}]}}}`
			} else {
				body = `{"code":0,"data":{"page":{"total":2},"items_lists":{"series_list":[{"meta":{"series_id":"4001","name":"fixture series","mtime":150}}]}}}`
			}
		case "/x/v3/fav/folder/collected/list":
			if query.Get("up_mid") != "15" || query.Get("pn") != "1" {
				t.Errorf("unexpected subscription query: %v", query)
			}
			body = `{"code":0,"data":{"has_more":false,"list":[
				{"id":4001,"type":21,"title":"fixture season","upper":{"mid":15,"name":"owner"}},
				{"id":4001,"type":11,"title":"fixture favorite","upper":{"mid":15,"name":"owner"}}
			]}}`
		case "/x/web-interface/nav":
			signed.Add(1)
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/polymer/web-space/seasons_archives_list":
			seasonPages.Add(1)
			if query.Get("season_id") != "4001" || query.Get("mid") != "15" || query.Get("w_rid") == "" {
				t.Errorf("invalid season archives query: %v", query)
			}
			if query.Get("page_num") == "1" {
				body = `{"code":0,"data":{"page":{"page_num":1,"page_size":1,"total":2},"archives":[{"bvid":"BV1abcdefgh2","title":"first","pubdate":1795680000}]}}`
			} else {
				body = `{"code":0,"data":{"page":{"page_num":2,"page_size":1,"total":2},"archives":[{"bvid":"BV1abcdefgh3","title":"blocked","pubdate":1795680100}]}}`
			}
		case "/x/series/archives":
			seriesPages.Add(1)
			if query.Get("series_id") != "4001" || query.Get("mid") != "15" || query.Get("pn") != "1" || query.Get("w_rid") == "" {
				t.Errorf("invalid series archives query: %v", query)
			}
			body = `{"code":0,"data":{"page":{"num":1,"size":30,"total":1},"archives":[{"bvid":"BV1abcdefgh2","title":"first","pubdate":1795680000}]}}`
		case "/x/web-interface/view":
			details.Add(1)
			if query.Get("bvid") != "BV1abcdefgh2" {
				t.Errorf("blocked video reached details: %v", query)
			}
			body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","title":"shared video","duration":61,"pages":[{"cid":123,"page":1,"part":"P1"}]}}`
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
	if rec := call("GET", "/api/user/collections/15?page_size=1", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"cover":"season-cover"`) || !strings.Contains(rec.Body.String(), `"collection_type":"series"`) {
		t.Fatalf("list collections: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/user/subscribed-collections", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"collection_type":"favorite"`) || !strings.Contains(rec.Body.String(), `"collection_type":"season"`) {
		t.Fatalf("list subscriptions: %d %s", rec.Code, rec.Body)
	}
	season := `{"source_type":"collection","up_id":"15","source_id":"4001","name":"fixture season","path":"season","blacklist_keywords":["blocked"]}`
	series := `{"source_type":"collection","collection_type":"series","up_id":"15","source_id":"4001","name":"fixture series","path":"series","min_duration_seconds":60,"audio_only":true}`
	for _, input := range []string{season, series} {
		if rec := call("POST", "/api/video-sources", input); rec.Code != http.StatusOK {
			t.Fatalf("add collection: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := call("POST", "/api/video-sources", season); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate season: %d %s", rec.Code, rec.Body)
	}
	done := make(chan struct{})
	worker := task.NewWorker(db, s.logger, map[string]task.Handler{
		database.SyncCollectionTask: task.SourceSyncHandler(db, s.bili, database.CollectionKind, true),
	}, task.Options{PollInterval: 5 * time.Millisecond})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitCompleted := func(want int) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			var count int
			if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='completed'", database.SyncCollectionTask).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		var lastError string
		_ = db.SQL.QueryRow("SELECT last_error FROM task_queue WHERE task_type=? AND last_error<>'' LIMIT 1", database.SyncCollectionTask).Scan(&lastError)
		t.Fatalf("did not complete %d collection tasks: %s", want, lastError)
	}
	waitCompleted(2)
	for _, id := range []int{1, 2} {
		if rec := call("GET", fmt.Sprintf("/api/videos?collection=%d", id), ""); rec.Code != http.StatusOK ||
			!strings.Contains(rec.Body.String(), "shared video") || !strings.Contains(rec.Body.String(), `"total_count":1`) {
			t.Fatalf("collection %d videos: %d %s", id, rec.Code, rec.Body)
		}
	}
	var seriesPageID int32
	if err := db.SQL.QueryRow("SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.collection_id=2").Scan(&seriesPageID); err != nil {
		t.Fatal(err)
	}
	page, err := db.DownloadPage(ctx, seriesPageID)
	if err != nil || page.Folder != "series" || !page.AudioOnly {
		t.Fatalf("download settings: %+v %v", page, err)
	}
	if rec := call("POST", "/api/task-control/refresh", ""); rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	waitCompleted(4)
	var downloads int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil {
		t.Fatal(err)
	}
	if seasonPages.Load() != 4 || seriesPages.Load() != 2 || details.Load() != 3 || signed.Load() != 4 || downloads != 2 {
		t.Fatalf("unexpected scan state: season=%d series=%d detail=%d sign=%d downloads=%d",
			seasonPages.Load(), seriesPages.Load(), details.Load(), signed.Load(), downloads)
	}
}
