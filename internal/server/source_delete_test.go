package server

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/database"
	"biligo/internal/task"
)

func TestDeleteSourceOnlyRemovesOrphansAndRespectsFileChoice(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES
			(1,'favorite','42','fav1','media',1,'{"f_id":42}'),
			(2,'favorite','43','fav2','media',1,'{"f_id":43}'),
			(3,'collection','1:1:1','retained collection','media',1,'{"s_id":1,"m_id":1,"collection_type":1}');
		INSERT INTO video(id,bvid,name,source_id) VALUES(1,'a','orphan',1),
			(2,'b','retained',3),(3,'c','other source',2);
		INSERT INTO page(id,video_id,pid,cid,path) VALUES(1,1,1,42,'orphan.mp4'),
			(2,2,1,43,'retained.mp4'),(3,3,1,44,'other.mp4'),(4,1,2,45,'retained.mp4');
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,max_attempts)
		VALUES(?,'{}','pending','scan','1',3),(?,'{}','pending','media','1',3);
	`, database.SyncFavoriteTask, database.DownloadFavoritePageTask); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"orphan.mp4", "orphan.srt", "retained.mp4", "other.mp4"} {
		if err := os.WriteFile(filepath.Join(s.cfg.MediaDir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(path string, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodDelete, path, nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const first = "/api/video-sources/favorite/1"
	const second = "/api/video-sources/favorite/2"
	if rec := call(first, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous source deletion: %d", rec.Code)
	}
	rec := call(first+"?delete_local_files=true", "fixture-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "加入队列") {
		t.Fatalf("queue deletion: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(first, "fixture-token"); rec.Code != http.StatusConflict {
		t.Fatalf("second request silently changed file choice: %d %s", rec.Code, rec.Body.String())
	}
	runDeletion := func() {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.DeleteSourceTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim source deletion: %+v (%v)", job, err)
		}
		if err := task.SourceDeleteHandler(db, s.cfg.MediaDir)(ctx, *job, func(int64, int64) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	runDeletion()
	for _, name := range []string{"orphan.mp4", "orphan.srt"} {
		if _, err := os.Stat(filepath.Join(s.cfg.MediaDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("orphan path retained: %s (%v)", name, err)
		}
	}
	if rec := call(second, "fixture-token"); rec.Code != http.StatusOK {
		t.Fatalf("queue record-only deletion: %d %s", rec.Code, rec.Body.String())
	}
	runDeletion()
	for _, name := range []string{"retained.mp4", "other.mp4"} {
		if _, err := os.Stat(filepath.Join(s.cfg.MediaDir, name)); err != nil {
			t.Fatalf("shared or opted-out file deleted: %s (%v)", name, err)
		}
	}

	video, err := db.GetVideo(ctx, 2)
	if err != nil || video.Source == nil || video.Source.Type != "collection" || len(video.Pages) != 1 {
		t.Fatalf("shared video no longer belongs to collection: %+v (%v)", video, err)
	}
	var count int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM video").Scan(&count); err != nil || count != 1 {
		t.Fatalf("orphaned records not deleted: %d (%v)", count, err)
	}
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE public_id IN ('scan','media') AND status='cancelled'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("source work not cancelled: %d (%v)", count, err)
	}
}
