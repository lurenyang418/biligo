package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
)

func TestPugvSubscriptionScansReadyLessons(t *testing.T) {
	ctx := t.Context()
	s, db := newTestServer(t, "fixture-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/pugv/view/web/season" || r.URL.Query().Get("season_id") != "345" {
			t.Errorf("unexpected course request: %s", r.URL)
		}
		body := `{"code":0,"data":{"season_id":"345","up_info":{"uname":"Teacher"},"episodes":[
			{"id":"9007199254740999","cid":4,"aid":9,"title":"Lesson One","release_date":1580000000,"duration":20},
			{"id":"9007199254740999","cid":5,"aid":9,"title":"Duplicate","release_date":1580000000},
			{"id":77,"cid":6,"aid":9,"title":"Filtered trailer","release_date":1580000001},
			{"id":78,"cid":7,"aid":9,"title":"Unpublished placeholder","release_date":0},
			{"id":79,"cid":9,"aid":9,"title":"Scheduled stream","release_date":4102444800}
		]}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "fixture-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const route = "/api/video-sources"
	const payload = `{"source_type":"pugv","source_id":"ss345","name":"Course","path":"courses","blacklist_keywords":["trailer"]}`
	if rec := call("POST", route, payload); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source_type":"pugv"`) {
		t.Fatalf("create course: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", route, payload); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate course: %d %s", rec.Code, rec.Body)
	}
	handler := task.PugvSyncHandler(db, s.bili, true)
	for i := 0; i < 2; i++ {
		job, err := db.ClaimTask(ctx, []string{database.SyncPugvTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim course scan: %+v (%v)", job, err)
		}
		if err := handler(ctx, *job, func(done, total int64) error {
			return db.UpdateTaskProgress(ctx, *job, done, total)
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if rec := call("POST", "/api/task-control/refresh", ""); rec.Code != http.StatusOK {
				t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
			}
		}
	}
	if rec := call("GET", "/api/videos?pugv=1", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"total_count":1`) || !strings.Contains(rec.Body.String(), "Lesson One") ||
		!strings.Contains(rec.Body.String(), "Teacher") {
		t.Fatalf("course list: %d %s", rec.Code, rec.Body)
	}
	const lessonLink = "/cheese/play/ep9007199254740999"
	if rec := call("GET", "/api/videos/1/bvid", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), lessonLink) {
		t.Fatalf("course link: %d %s", rec.Code, rec.Body)
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil || page.CID != 4 || page.EpisodeType != database.PugvKind.EpisodeType() || page.Folder != "courses" {
		t.Fatalf("download metadata: %+v (%v)", page, err)
	}
	var downloads int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != 1 {
		t.Fatalf("expected one queued lesson after two scans, got %d (%v)", downloads, err)
	}
}
