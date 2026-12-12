package server

import (
	"context"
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

func TestVideoDeletionWaitsForDownloadAndKeepsSharedFiles(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO video(id,bvid,name,path) VALUES(1,'target','target','items'),(2,'other','other','items');
		INSERT INTO page(id,video_id,pid,cid,path) VALUES(1,1,1,42,'items/owned.mp4'),(2,1,2,43,'items/shared.mp4'),
			(3,2,1,43,'items/shared.mp4'),(4,2,2,44,'items/owned.es.mp4');
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,max_attempts,lease_until)
			VALUES(?,'{}','processing','busy','1',3,?), (?,'{}','pending','waiting','2',3,NULL);
	`, database.DownloadFavoritePageTask, time.Now().Add(time.Hour).UnixMilli(), database.RefreshDanmakuTask); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.cfg.MediaDir, "items")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"owned.mp4", "owned.srt", "shared.mp4", "shared.en.srt", "owned.es.mp4", "owned.es.ass", "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/videos/1", nil)
	req.Header.Set("Authorization", "fixture-token")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "加入队列") {
		t.Fatalf("delete request: %d %s", rec.Code, rec.Body.String())
	}
	job, err := db.ClaimTask(ctx, []string{database.DeleteVideoTask}, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim delete: %+v (%v)", job, err)
	}
	handler := task.VideoDeleteHandler(db, s.cfg.MediaDir)
	progress := func(int64, int64) error { return nil }
	if err := handler(ctx, *job, progress); !errors.Is(err, database.ErrVideoDownloadActive) {
		t.Fatalf("active task did not defer delete: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE task_queue SET status='completed' WHERE public_id='busy'"); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkVideoForDeletion(ctx, *job, 1); err != nil {
		t.Fatal(err)
	}
	// A restarted or retried worker must be able to continue from the marker.
	if err := handler(context.Background(), *job, progress); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"owned.mp4", "owned.srt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("owned media remained: %s (%v)", name, err)
		}
	}
	for _, name := range []string{"shared.mp4", "shared.en.srt", "owned.es.mp4", "owned.es.ass", "other.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("shared or unrelated media removed: %s (%v)", name, err)
		}
	}
	var deleted bool
	var pages int
	var status string
	err = db.SQL.QueryRowContext(ctx, `SELECT deleted,(SELECT count(*) FROM page WHERE video_id=1),
		(SELECT status FROM task_queue WHERE public_id='waiting') FROM video WHERE id=1`).Scan(&deleted, &pages, &status)
	if err != nil || !deleted || pages != 0 || status != "cancelled" {
		t.Fatalf("incomplete delete: deleted=%v pages=%d queue=%s (%v)", deleted, pages, status, err)
	}
}

func TestVideoDeletionCleansEmptyParentsAndPreservesLibraryDirectories(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','42','library','library',1,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,path,source_id) VALUES
			(1,'target','target','library/season/video',1),
			(2,'other','other','library/shared',1);
		INSERT INTO page(id,video_id,pid,cid,path) VALUES
			(1,1,1,41,'library/season/video/clip.mp4'),
			(2,1,2,42,'library/retained/clip.mp4'),
			(3,1,3,43,'library/shared/clip.mp4');`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"library/season/video/clip.mp4", "library/retained/clip.mp4",
		"library/retained/user.txt", "library/shared/clip.mp4"} {
		path := filepath.Join(s.cfg.MediaDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.QueueVideoDeletion(ctx, 1); err != nil {
		t.Fatal(err)
	}
	job, err := db.ClaimTask(ctx, []string{database.DeleteVideoTask}, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim delete: %+v (%v)", job, err)
	}
	handler := task.VideoDeleteHandler(db, s.cfg.MediaDir)
	if err := handler(ctx, *job, func(int64, int64) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"library/season", "library/season/video", "library/retained/clip.mp4", "library/shared/clip.mp4"} {
		if _, err := os.Stat(filepath.Join(s.cfg.MediaDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("empty directory or owned file remains: %s (%v)", name, err)
		}
	}
	for _, name := range []string{"library", "library/shared", "library/retained/user.txt"} {
		if _, err := os.Stat(filepath.Join(s.cfg.MediaDir, name)); err != nil {
			t.Fatalf("registered directory or user file removed: %s (%v)", name, err)
		}
	}
	if err := handler(ctx, *job, func(int64, int64) error { return nil }); err != nil {
		t.Fatalf("repeated deletion: %v", err)
	}
}
