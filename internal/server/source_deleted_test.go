package server

import (
	"errors"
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

func TestOneShotSourceScanRestoresOnlyConfirmedRecords(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,enabled,meta_json) VALUES(1,'favorite','42',1,'{"f_id":42}'),(2,'favorite','43',1,'{"f_id":43}');
		INSERT INTO video(id,bvid,name,source_id,deleted,valid) VALUES
			(1,'BV1abcdefgh2','available',1,1,0),(2,'BV1abcdefgh3','unavailable',1,1,0),
			(3,'BV1abcdefgh2','different source',2,1,0);
		INSERT INTO page(id,video_id,pid,cid,path,download_status) VALUES
			(1,1,1,42,'existing.mp4',56),(2,2,1,43,NULL,0),(3,3,1,42,NULL,0);
	`); err != nil {
		t.Fatal(err)
	}
	failList := true
	client := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/x/v3/fav/resource/list":
			body = `{"code":0,"data":{"has_more":false,"medias":[{"type":2,"bvid":"BV1abcdefgh2","title":"available"},{"type":2,"bvid":"BV1abcdefgh3","title":"unavailable"}]}}`
			if failList {
				body = `{"code":-412}`
			}
		case "/x/web-interface/view":
			body = `{"code":-404}`
			if r.URL.Query().Get("bvid") == "BV1abcdefgh2" {
				body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","title":"restored","pages":[{"cid":52,"page":1,"part":"P1"}]}}`
			}
		default:
			t.Fatalf("unexpected upstream route: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(suffix, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/video-sources/favorite/1/"+suffix, strings.NewReader(body))
		req.Header.Set("Authorization", "fixture-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	claim := func() *database.Task {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.SyncFavoriteTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim scan: %+v (%v)", job, err)
		}
		return job
	}
	if rec := call("scan-deleted", `{"scan_deleted_videos":true}`); rec.Code != http.StatusOK {
		t.Fatalf("enable persistent mode: %d %s", rec.Code, rec.Body.String())
	}
	stale := claim()
	if rec := call("scan-deleted-once", `{"scan_deleted_videos_once":true}`); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"scan_deleted_videos":false`) {
		t.Fatalf("enable one-shot mode: %d %s", rec.Code, rec.Body.String())
	}
	if err := db.FinishSourceScan(ctx, *stale, database.FavoriteKind, 1, 0); !errors.Is(err, database.ErrLeaseLost) {
		t.Fatalf("old scan retained its lease: %v", err)
	}
	handler := task.SourceSyncHandler(db, client, database.FavoriteKind, false)
	progress := func(int64, int64) error { return nil }
	job := claim()
	if err := handler(ctx, *job, progress); err == nil {
		t.Fatal("expected upstream failure")
	}
	var once bool
	if err := db.SQL.QueryRowContext(ctx, "SELECT scan_deleted_videos_once FROM source WHERE id=1").Scan(&once); err != nil || !once {
		t.Fatalf("failed scan consumed one-shot state: %v (%v)", once, err)
	}
	if err := db.FinishTask(ctx, *job, false, false, "fixture failure", 0); err != nil {
		t.Fatal(err)
	}
	failList = false
	job = claim()
	if err := handler(ctx, *job, progress); err != nil {
		t.Fatal(err)
	}
	var deleted, valid bool
	var cid int64
	var path string
	if err := db.SQL.QueryRowContext(ctx, `SELECT v.deleted,v.valid,p.cid,p.path FROM video v JOIN page p ON p.video_id=v.id WHERE v.id=1`).
		Scan(&deleted, &valid, &cid, &path); err != nil || deleted || !valid || cid != 42 || path != "existing.mp4" {
		t.Fatalf("restored record = deleted:%v valid:%v cid:%d path:%s (%v)", deleted, valid, cid, path, err)
	}
	var stillDeleted int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM video WHERE id IN (2,3) AND deleted=1").Scan(&stillDeleted); err != nil || stillDeleted != 2 {
		t.Fatalf("restored an unconfirmed or out-of-scope video: %d (%v)", stillDeleted, err)
	}
	if err := db.SQL.QueryRowContext(ctx, "SELECT scan_deleted_videos_once FROM source WHERE id=1").Scan(&once); err != nil || once {
		t.Fatalf("successful scan did not clear one-shot state: %v (%v)", once, err)
	}
}
