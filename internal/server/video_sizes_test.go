package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"biligo/internal/database"
	"biligo/internal/task"
)

func TestVideoSizeSortingBackfillsRecordedMedia(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	media := filepath.Join(root, "part.mp4")
	outside := filepath.Join(t.TempDir(), "other.mp4")
	for path, size := range map[string]int{media: 10, outside: 99, filepath.Join(root, "extra.mp4"): 7} {
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.mp4")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name,total_file_size_bytes)
		VALUES(1,'BV1','Backfill',NULL),(2,'BV2','Known',15),(3,'BV3','Undownloaded',NULL),(4,'BV4','Known blank',12)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO page(video_id,pid,path) VALUES
		(1,1,'part.mp4'),(1,2,?),(1,3,'extra.mp4'),(1,4,'missing.mp4'),(1,5,?),(1,6,'escape.mp4'),
		(3,1,NULL),(4,1,'extra.mp4')`, media, outside); err != nil {
		t.Fatal(err)
	}

	list := func(query string, pending bool, want ...int32) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/videos?"+query, nil)
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		var response struct{ Data database.VideoList }
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		var ids []int32
		for _, video := range response.Data.Videos {
			ids = append(ids, video.ID)
		}
		if !slices.Equal(ids, want) || response.Data.FileSizeStatsPending != pending {
			t.Fatalf("list = %v, pending = %v; want %v, %v", ids, response.Data.FileSizeStatsPending, want, pending)
		}
	}
	list("sort_by=id", false, 4, 3, 2, 1)
	list("sort_by=file_size&query=Known", false, 2, 4)
	list("sort_by=file_size", true, 2, 4, 3, 1)
	list("sort_by=file_size&page=10&page_size=10", true)

	kinds := []string{database.BackfillVideoSizesTask}
	job, err := db.ClaimTask(ctx, kinds, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim backfill: %v, %v", job, err)
	}
	if err := db.RecordVideoSize(ctx, *job, 1, []string{"old.mp4"}, 1000); err != nil {
		t.Fatal(err)
	}
	list("sort_by=file_size", true, 2, 4, 3, 1)
	if err := task.VideoSizeBackfillHandler(db, root)(ctx, *job, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	list("sort_by=file_size", false, 1, 2, 4, 3)

	for id, want := range map[int]int64{1: 17, 2: 15, 4: 12} {
		var got int64
		err := db.SQL.QueryRowContext(ctx, "SELECT total_file_size_bytes FROM video WHERE id=?", id).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("video %d size = %d, %v; want %d", id, got, err, want)
		}
	}
	var undownloaded sql.NullInt64
	if err := db.SQL.QueryRowContext(ctx, "SELECT total_file_size_bytes FROM video WHERE id=3").Scan(&undownloaded); err != nil || undownloaded.Valid {
		t.Fatalf("undownloaded size = %v, %v", undownloaded, err)
	}
	if duplicate, err := db.ClaimTask(ctx, kinds, time.Minute); err != nil || duplicate != nil {
		t.Fatalf("duplicate backfill: %v, %v", duplicate, err)
	}
}
