package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
)

func TestBangumiSubscriptionScansAndMergesSeasonSelection(t *testing.T) {
	ctx := t.Context()
	s, db := newTestServer(t, "fixture-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	transport := upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body string
		if r.URL.Path != "/pgc/view/web/season" {
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
		}
		q := r.URL.Query()
		switch {
		case q.Get("ep_id") == "9":
			body = `{"code":0,"result":{"season_id":101}}`
		case q.Get("season_id") == "101":
			body = `{"code":0,"result":{"season_id":101,"title":"Fixture series","seasons":[{"season_id":101},{"season_id":102}],"episodes":[
				{"id":9,"bvid":"BV1abcdefgh2","cid":40,"show_title":"first episode","duration":21000,"pub_time":1580000000},
				{"id":10,"bvid":"BV1abcdefgh3","cid":41,"show_title":"blocked trailer","duration":1000},
				{"id":12,"aid":8801,"cid":43,"title":"001","show_title":"upcoming episode","section_type":1}
			]}}`
		case q.Get("season_id") == "102":
			body = `{"code":0,"result":{"season_id":102,"title":"Fixture second season","seasons":[{"season_id":101},{"season_id":102}],"episodes":[
				{"id":"11","aid":8800,"cid":42,"title":"007","show_title":"second season episode","duration":85000,"pub_time":1580000010},
				{"id":"13","aid":8802,"cid":44,"title":"007","show_title":"alternate preview","section_type":1}
			]}}`
		default:
			t.Errorf("unexpected query: %v", q)
			body = `{"code":-404}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s.bili = bilibili.New(transport)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "fixture-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const route = "/api/video-sources"
	const payload = `{"source_type":"bangumi","ep_id":"ep9","name":"series","path":"series","blacklist_keywords":["trailer"]}`
	if rec := call("POST", route, payload); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source_id":1`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", route, payload); rec.Code != 409 {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}
	claim := func() database.Task {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.SyncBangumiTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim: %+v (%v)", job, err)
		}
		return *job
	}
	run := func() {
		t.Helper()
		job := claim()
		if err := task.BangumiSyncHandler(db, s.bili, true)(ctx, job, func(done, total int64) error {
			return db.UpdateTaskProgress(ctx, job, done, total)
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if rec := call("GET", "/api/videos?bangumi=1", ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"total_count":1`) || strings.Contains(rec.Body.String(), "trailer") {
		t.Fatalf("first scan: %d %s", rec.Code, rec.Body)
	}
	var specialNumber int
	if err := db.SQL.QueryRow("SELECT episode_number FROM video WHERE ep_id='9'").Scan(&specialNumber); err != nil || specialNumber != 3 {
		t.Fatalf("special episode number = %d (%v), want 3", specialNumber, err)
	}
	if rec := call("POST", "/api/task-control/refresh", ""); rec.Code != 200 {
		t.Fatalf("queue rescan: %d %s", rec.Code, rec.Body)
	}
	stale := claim()
	merge := `{"source_type":"bangumi","source_id":"ss102","selected_seasons":["102"],"merge_to_source_id":1}`
	if rec := call("POST", route, merge); rec.Code != 200 {
		t.Fatalf("merge: %d %s", rec.Code, rec.Body)
	}
	if err := db.UpdateTaskProgress(ctx, stale, 0, 1); !errors.Is(err, database.ErrLeaseLost) {
		t.Fatalf("old scan still owns its lease: %v", err)
	}
	run()
	if rec := call("GET", "/api/videos?bangumi=1", ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"total_count":2`) ||
		!strings.Contains(rec.Body.String(), `"bangumi_title":"Fixture series"`) ||
		!strings.Contains(rec.Body.String(), `"bangumi_title":"Fixture second season"`) {
		t.Fatalf("merged scan: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", route, `{"source_type":"bangumi","source_id":"101","download_all_seasons":true,"merge_to_source_id":1}`); rec.Code != 200 {
		t.Fatalf("all-seasons merge: %d %s", rec.Code, rec.Body)
	}
	run()
	if rec := call("GET", "/api/video-sources/bangumi/list", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"download_all_seasons":true`) {
		t.Fatalf("stored all-season mode: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/videos?bangumi=1", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total_count":2`) {
		t.Fatalf("repeated seasons created duplicate videos: %d %s", rec.Code, rec.Body)
	}

	var pageID, videoID int32
	if err := db.SQL.QueryRow(`SELECT p.id,v.id FROM page p JOIN video v ON v.id=p.video_id
		WHERE v.ep_id='11' AND v.season_number=2 AND v.season_id='102' AND v.episode_number=7`).Scan(&pageID, &videoID); err != nil {
		t.Fatal(err)
	}
	if rec := call("PUT", "/api/config", `{"bangumi_name":"S{{season_pad}}E{{pid_pad}}"}`); rec.Code != 200 {
		t.Fatalf("save bangumi template: %d %s", rec.Code, rec.Body)
	}
	checkFilename := func(id int32, want string) {
		t.Helper()
		page, err := db.DownloadPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		input, err := db.NamingMedia(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := db.NamingSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		target, err := settings.Resolve("series", input, ".mp4")
		if err != nil || filepath.Base(target) != want {
			t.Fatalf("resolved episode path: %q (%v), want %q", target, err, want)
		}
	}
	checkFilename(pageID, "S02E07.mp4")
	s.bili = bilibili.New(transport)
	if rec := call("GET", "/api/videos/"+fmt.Sprint(videoID), ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"bangumi_title":"Fixture second season"`) {
		t.Fatalf("season title in detail: %d %s", rec.Code, rec.Body)
	}
	var queuedID string
	if err := db.SQL.QueryRow("SELECT public_id FROM task_queue WHERE task_type=? AND dedupe_key=?", database.DownloadFavoritePageTask, fmt.Sprint(pageID)).Scan(&queuedID); err != nil {
		t.Fatal(err)
	}
	if rec := call("POST", "/api/pages/"+fmt.Sprint(pageID)+"/download", ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), queuedID) {
		t.Fatalf("manual queue did not reuse automatically queued task: %d %s", rec.Code, rec.Body)
	}
	var downloads int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != 2 {
		t.Fatalf("expected two distinct episode downloads, got %d (%v)", downloads, err)
	}

	if rec := call("GET", "/api/videos/"+fmt.Sprint(pageID)+"/bvid", ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "/bangumi/play/ep11") {
		t.Fatalf("episode link: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/config", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"skip_bangumi_preview":true`) {
		t.Fatalf("preview default: %d %s", rec.Code, rec.Body)
	}
	if rec := call("PUT", "/api/config", `{"skip_bangumi_preview":false}`); rec.Code != 200 {
		t.Fatalf("allow previews: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/task-control/refresh", ""); rec.Code != 200 {
		t.Fatalf("queue scan with previews enabled: %d %s", rec.Code, rec.Body)
	}
	run()
	if rec := call("GET", "/api/videos?bangumi=1", ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"total_count":4`) ||
		!strings.Contains(rec.Body.String(), "upcoming episode") || strings.Contains(rec.Body.String(), "blocked trailer") {
		t.Fatalf("preview-enabled scan: %d %s", rec.Code, rec.Body)
	}
	var variantPage int32
	if err := db.SQL.QueryRow("SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.ep_id='13'").Scan(&variantPage); err != nil {
		t.Fatal(err)
	}
	checkFilename(pageID, "S02E07-ep11.mp4")
	checkFilename(variantPage, "S02E07-ep13.mp4")
}
