package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/database"
)

func TestRetryChargeVideosReusesQueueEntryAndFiltersPages(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,enabled,download_charge_videos,meta_json) VALUES
			(1,'favorite','42',1,0,'{"f_id":42}'),(2,'favorite','43',1,1,'{"f_id":43}');
		INSERT INTO video(id,bvid,name,source_id,is_charge_video,download_status) VALUES
			(1,'charge-1','charge',1,1,28673),(2,'ordinary','ordinary',1,0,28672),(3,'charge-2','other',2,1,28672);
		INSERT INTO page(id,video_id,pid,cid,path,download_status) VALUES
			(1,1,1,42,NULL,97),(2,1,2,43,'existing.mp4',56),(3,2,1,44,NULL,32),
			(4,3,1,45,NULL,32),(5,1,3,46,NULL,32);
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,max_attempts,attempts) VALUES
			(?,'{"page_id":1}','failed','original','1',3,3), (?,'{"page_id":5}','pending','already-queued','5',3,0);
	`, database.DownloadFavoritePageTask, database.DownloadFavoritePageTask); err != nil {
		t.Fatal(err)
	}
	call := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/video-sources/favorite/1/retry-charge-videos", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := call(""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous retry: %d", rec.Code)
	}
	if rec := call("fixture-token"); rec.Code != http.StatusConflict {
		t.Fatalf("retry with source option disabled: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE source SET download_charge_videos=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	rec := call("fixture-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"resetted_pages_count":1`) {
		t.Fatalf("retry charge: %d %s", rec.Code, rec.Body.String())
	}
	var attempts, total int
	var status string
	if err := db.SQL.QueryRowContext(ctx, "SELECT status,attempts,(SELECT count(*) FROM task_queue) FROM task_queue WHERE public_id='original'").
		Scan(&status, &attempts, &total); err != nil || status != "pending" || attempts != 0 || total != 2 {
		t.Fatalf("retry did not reuse task: %s %d %d (%v)", status, attempts, total, err)
	}
	detail, err := db.GetVideo(ctx, 1)
	if err != nil || detail.Video.DownloadStatus != ([5]uint32{1}) ||
		detail.Pages[0].DownloadStatus != ([5]uint32{1, 0, 1}) || detail.Pages[1].DownloadStatus[1] != 7 ||
		detail.Pages[2].DownloadStatus[1] != 4 {
		t.Fatalf("retry modified unrelated statuses: %+v (%v)", detail, err)
	}
	if rec := call("fixture-token"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"resetted":false`) {
		t.Fatalf("duplicate retry: %d %s", rec.Code, rec.Body.String())
	}
}
