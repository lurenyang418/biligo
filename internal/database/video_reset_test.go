package database

import (
	"errors"
	"testing"
	"time"
)

func TestVideoResetPreservesMediaAndHonorsBatchFilters(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,enabled,meta_json) VALUES(1,'favorite','41',1,'{"f_id":41}'),(2,'favorite','42',1,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,source_id,download_status) VALUES(1,'fixture-1','first',1,28672),(2,'fixture-2','second',2,28672);
		INSERT INTO page(id,video_id,pid,height,path,download_status) VALUES
			(1,1,1,1080,'first.mp4',63),(2,1,2,360,NULL,32),(3,2,1,1080,NULL,32);
	`); err != nil {
		t.Fatal(err)
	}
	favorite, height := int32(1), uint32(720)
	results, err := db.ResetVideos(ctx, VideoListQuery{Favorite: &favorite, MinHeight: &height})
	if err != nil || results.ResettedVideos != 1 || results.ResettedPages != 1 || !results.Resetted {
		t.Fatalf("batch reset: %+v (%v)", results, err)
	}
	if untouched, err := db.GetVideo(ctx, 2); err != nil || untouched.Pages[0].DownloadStatus[1] != 4 {
		t.Fatalf("batch reset affected another source: %+v (%v)", untouched, err)
	}
	first, err := db.GetVideo(ctx, 1)
	if err != nil || first.Video.DownloadStatus[4] != 0 || first.Pages[0].DownloadStatus[1] != 7 ||
		first.Pages[1].DownloadStatus[1] != 0 {
		t.Fatalf("failure reset touched success or missed a lower resolution page: %+v (%v)", first, err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,lease_until,max_attempts)
		VALUES(?, '{}', 'processing', 'fixture', '1', ?, 3)`, DownloadFavoritePageTask, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ResetVideo(ctx, 1, true); !errors.Is(err, ErrVideoDownloadActive) {
		t.Fatalf("running task should block reset: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE task_queue SET status='completed' WHERE public_id='fixture'"); err != nil {
		t.Fatal(err)
	}
	forced, err := db.ResetVideo(ctx, 1, true)
	if err != nil || !forced.Resetted || forced.Pages[0].DownloadStatus != ([5]uint32{}) ||
		forced.Pages[0].Path == nil || *forced.Pages[0].Path != "first.mp4" {
		t.Fatalf("force reset did not preserve media path: %+v (%v)", forced, err)
	}
}
