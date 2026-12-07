package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
)

func TestSubmissionUGCAndStandaloneMultiPageShareSeasonalLibrary(t *testing.T) {
	ctx := t.Context()
	s, db := newTestServer(t, "secret-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var details []string
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/space/wbi/arc/search":
			body = `{"code":0,"data":{"page":{"count":5},"list":{"vlist":[
				{"bvid":"BV1abcdefgh2","title":"New UGC upload","created":1900,"season_id":200},
				{"bvid":"BV1abcdefgh3","title":"Independent multipart","created":1800},
				{"bvid":"BV1abcdefgh4","title":"Older UGC member","created":1700,"season_id":"200"},
				{"bvid":"BV1abcdefgh5","title":"Old UGC collection","created":1600},
				{"bvid":"BV1abcdefgh6","title":"Foreign collection","created":1500,"season_id":999}
			]}}}`
		case "/x/web-interface/view":
			bvid := r.URL.Query().Get("bvid")
			details = append(details, bvid)
			page := `{"cid":10,"page":1,"part":"P1"}`
			var date int64
			var membership string
			switch bvid {
			case "BV1abcdefgh2":
				date = 1900
				membership = `,"ugc_season":{"id":"200","mid":"42","title":"New UGC",
					"sections":[{"episodes":[{"bvid":"BV1abcdefgh4"},{"bvid":"BV1abcdefgh2"}]}]}`
			case "BV1abcdefgh3":
				date = 1800
				page += `,{"cid":11,"page":2,"part":"P2"}`
			case "BV1abcdefgh4":
				date = 1700
				page += `,{"cid":11,"page":2,"part":"P2"}`
			case "BV1abcdefgh5":
				date = 1600
				membership = `,"ugc_season":{"id":100,"mid":42,"title":"Old UGC","episodes":[{"bvid":"BV1abcdefgh5"}]}`
			case "BV1abcdefgh6":
				date = 1500
				membership = `,"ugc_season":{"id":999,"mid":70,"title":"Foreign UGC"}`
			default:
				t.Fatalf("unexpected BVID %s", bvid)
			}
			body = fmt.Sprintf(`{"code":0,"data":{"aid":1,"bvid":%q,"title":%q,"pubdate":%d,
				"pages":[%s],"owner":{"mid":42,"name":"different display name"}%s}}`, bvid, bvid, date, page, membership)
		default:
			t.Fatalf("unexpected endpoint: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, payload string) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(payload))
		request.Header.Set("Authorization", "secret-token")
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body)
		}
	}
	call("POST", "/api/video-sources", `{"source_type":"submission","source_id":"42","name":"Uploader","path":"uploads"}`)
	call("PUT", "/api/config", `{"collection_folder_mode":"up_seasonal","collection_unified_name":"S{{season_pad}}E{{episode_pad}}"}`)
	// A previously stored single page has no UGC classification. Its original
	// download location remains authoritative when membership is backfilled.
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name,submission_id,favtime) VALUES(50,'BV1abcdefgh4','Cached',1,1700);
		INSERT INTO page(video_id,pid,cid,path) VALUES(50,1,10,'uploads/previous.mp4')`); err != nil {
		t.Fatal(err)
	}
	job, err := db.ClaimTask(ctx, []string{database.SyncSubmissionTask}, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim: %v (%v)", job, err)
	}
	handler := task.SourceSyncHandler(db, s.bili, database.SubmissionKind, true)
	if err := handler(ctx, *job, func(done, total int64) error {
		return db.UpdateTaskProgress(ctx, *job, done, total)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(details, "BV1abcdefgh4") {
		t.Fatalf("cached upload was not classified: %v", details)
	}
	settings, err := db.NamingSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		bvid string
		pid  int
		want string
	}{
		{"BV1abcdefgh5", 1, "Season 01/S01E01.mp4"},
		{"BV1abcdefgh4", 2, "Season 02/S02E02.mp4"},
		{"BV1abcdefgh2", 1, "Season 02/S02E03.mp4"},
		{"BV1abcdefgh3", 2, "Season 03/S03E02.mp4"},
		{"BV1abcdefgh6", 1, ""},
	} {
		var id int32
		if err := db.SQL.QueryRowContext(ctx, `SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.bvid=? AND p.pid=?`, tc.bvid, tc.pid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		page, err := db.DownloadPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		media, err := db.NamingMedia(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		target, err := settings.ResolveLayout(page.Folder, media, ".mp4")
		if tc.want == "" {
			if media.SubmissionGroup || target.SeriesDir != "" || err != nil {
				t.Fatalf("foreign membership affected filename: %+v (%v)", target, err)
			}
			continue
		}
		want := filepath.Join("uploads", "Uploader", "Uploader合集", filepath.FromSlash(tc.want))
		if err != nil || target.Path != want {
			t.Fatalf("%s P%d path = %s, want %s (%v)", tc.bvid, tc.pid, target.Path, want, err)
		}
	}
	var saved string
	if err := db.SQL.QueryRowContext(ctx, "SELECT path FROM page WHERE video_id=50 AND pid=1").Scan(&saved); err != nil || saved != "uploads/previous.mp4" {
		t.Fatalf("saved media path = %q (%v)", saved, err)
	}
	var downloads int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != 6 {
		t.Fatalf("downloads queued = %d (%v)", downloads, err)
	}
}
