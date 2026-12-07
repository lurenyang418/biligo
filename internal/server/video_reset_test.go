package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVideoStatusEditsRollbackWhenPageBelongsToAnotherVideo(t *testing.T) {
	s, db := newTestServer(t, "edit-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name) VALUES (1,'fixture-1','first'),(2,'fixture-2','second');
		INSERT INTO page(id,video_id,pid) VALUES (10,1,1),(20,2,1);`); err != nil {
		t.Fatal(err)
	}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/videos/1/update-status", strings.NewReader(body))
		req.Header.Set("Authorization", "edit-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, bad := range []string{
		`{"video_updates":[{"status_index":0,"status_value":7}],"page_updates":[{"page_id":20,"updates":[{"status_index":1,"status_value":7}]}]}`,
		`{"video_updates":[{"status_index":0}]}`,
		`{"video_updates":[{"status_index":0,"status_value":8}]}`,
	} {
		if rec := call(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid update = %d %s", rec.Code, rec.Body.String())
		}
	}
	before, err := db.GetVideo(ctx, 1)
	if err != nil || before.Video.DownloadStatus[0] != 0 {
		t.Fatalf("invalid update partially persisted: %+v (%v)", before, err)
	}
	rec := call(`{"video_updates":[{"status_index":0,"status_value":7}],"page_updates":[{"page_id":10,"updates":[{"status_index":1,"status_value":4}]}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success":true`) {
		t.Fatalf("valid edit = %d %s", rec.Code, rec.Body.String())
	}
	after, err := db.GetVideo(ctx, 1)
	if err != nil || after.Video.DownloadStatus[0] != 7 || after.Pages[0].DownloadStatus[1] != 4 {
		t.Fatalf("valid update did not persist: %+v (%v)", after, err)
	}
}

func TestSelectiveResetUsesSeparateIndexesAndJSONSourceFilter(t *testing.T) {
	s, db := newTestServer(t, "reset-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO video(id,bvid,name,source_type,source_id,download_status)
		VALUES(1,'fixture-1','first',2,11,49),(2,'fixture-2','second',2,12,49);
		INSERT INTO page(id,video_id,pid,download_status) VALUES(1,1,1,121),(2,2,1,121);
	`); err != nil {
		t.Fatal(err)
	}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/videos/reset-specific-tasks", strings.NewReader(body))
		req.Header.Set("Authorization", "reset-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, bad := range []string{`{}`, `{"task_indexes":[5]}`, `{"page_task_indexes":[null]}`} {
		if rec := call(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid task indexes = %d %s", rec.Code, rec.Body.String())
		}
	}
	rec := call(`{"pugv":11,"video_task_indexes":[0,0],"page_task_indexes":[2]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"resetted_pages_count":1`) {
		t.Fatalf("selective reset = %d %s", rec.Code, rec.Body.String())
	}
	first, err := db.GetVideo(ctx, 1)
	if err != nil || first.Video.DownloadStatus != ([5]uint32{0, 6}) ||
		first.Pages[0].DownloadStatus != ([5]uint32{1, 7}) {
		t.Fatalf("selective reset modified wrong states: %+v (%v)", first, err)
	}
	second, err := db.GetVideo(ctx, 2)
	if err != nil || second.Video.DownloadStatus != ([5]uint32{1, 6}) || second.Pages[0].DownloadStatus != ([5]uint32{1, 7, 1}) {
		t.Fatalf("selective reset affected another source: %+v (%v)", second, err)
	}
	if rec := call(`{"pugv":11,"force":true,"task_indexes":[1]}`); rec.Code != http.StatusOK {
		t.Fatalf("forced selective reset = %d %s", rec.Code, rec.Body.String())
	}
	first, err = db.GetVideo(ctx, 1)
	if err != nil || first.Video.DownloadStatus[1] != 0 || first.Pages[0].DownloadStatus[1] != 0 {
		t.Fatalf("forced reset did not clear common index: %+v (%v)", first, err)
	}
}
