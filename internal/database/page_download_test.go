package database

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSyncVideoDownloadStatusFromPagesAndStartupRepair(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "biligo.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','100','fav','fav',1,'{"f_id":100}');
		INSERT INTO video(id,bvid,name,source_id,download_status) VALUES
			(1,'BV1','normal',1,0),
			(2,'BV2','sidecar-fail',1,0),
			(3,'BV3','m4a-only',1,0),
			(4,'BV4','stuck-complete',1,28672);
		INSERT INTO page(id,video_id,pid,cid,name,download_status) VALUES
			(1,1,1,101,'p1',0),
			(2,2,1,102,'p1',0),
			(3,3,1,103,'p1',0),
			(4,4,1,104,'p1',32767);
	`); err != nil {
		t.Fatal(err)
	}

	claimJob := func(pageID int32) Task {
		t.Helper()
		if _, err := db.QueuePageDownload(ctx, pageID); err != nil {
			t.Fatal(err)
		}
		job, err := db.ClaimTask(ctx, []string{DownloadFavoritePageTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim task for page %d: job=%v err=%v", pageID, job, err)
		}
		return *job
	}

	// 1. Normal video: media + cover/NFO completes all 5 video slots and statusComplete bit.
	job1 := claimJob(1)
	page1 := DownloadPage{ID: 1, VideoID: 1, CID: 101}
	if err := db.RecordPageDownload(ctx, job1, page1, "fav/v1/p1.mp4", 1024); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPageMediaSidecars(ctx, job1, page1, "fav/v1/p1.mp4", PageCoverMask|PageNFOMask, 7|(7<<6)); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, job1, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	var raw1 uint32
	if err := db.SQL.QueryRowContext(ctx, `SELECT download_status FROM video WHERE id=1`).Scan(&raw1); err != nil {
		t.Fatal(err)
	}
	if raw1 != (videoAllSlotsMask | statusComplete) {
		t.Fatalf("video 1 status = %d, want %d", raw1, videoAllSlotsMask|statusComplete)
	}
	detail1, err := db.GetVideo(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if detail1.Video.DownloadStatus != [5]uint32{7, 7, 7, 7, 7} {
		t.Fatalf("video 1 decoded status = %v", detail1.Video.DownloadStatus)
	}

	// 2. Sidecar failure marks failed slot on video and keeps statusComplete cleared.
	job2 := claimJob(2)
	page2 := DownloadPage{ID: 2, VideoID: 2, CID: 102}
	if err := db.RecordPageDownload(ctx, job2, page2, "fav/v2/p1.mp4", 1024); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPageMediaSidecars(ctx, job2, page2, "fav/v2/p1.mp4", PageCoverMask|PageNFOMask, 7|(1<<6)); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, job2, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	var raw2 uint32
	if err := db.SQL.QueryRowContext(ctx, `SELECT download_status FROM video WHERE id=2`).Scan(&raw2); err != nil {
		t.Fatal(err)
	}
	if raw2&statusComplete != 0 {
		t.Fatalf("video 2 should not have complete bit set: %d", raw2)
	}
	detail2, err := db.GetVideo(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if detail2.Video.DownloadStatus != [5]uint32{7, 1, 0, 0, 7} {
		t.Fatalf("video 2 decoded status = %v", detail2.Video.DownloadStatus)
	}

	// 3. M4A-only download skips sidecars and completes all 5 video slots directly.
	job3 := claimJob(3)
	page3 := DownloadPage{ID: 3, VideoID: 3, CID: 103, AudioOnly: true, M4AOnly: true}
	if err := db.RecordPageDownload(ctx, job3, page3, "fav/v3/p1.m4a", 512); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, job3, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	var raw3 uint32
	if err := db.SQL.QueryRowContext(ctx, `SELECT download_status FROM video WHERE id=3`).Scan(&raw3); err != nil {
		t.Fatal(err)
	}
	if raw3 != (videoAllSlotsMask | statusComplete) {
		t.Fatalf("video 3 status = %d, want %d", raw3, videoAllSlotsMask|statusComplete)
	}

	// 4. Startup repair fixes previously stuck video (28672) whose pages already completed.
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var raw4 uint32
	if err := db.SQL.QueryRowContext(ctx, `SELECT download_status FROM video WHERE id=4`).Scan(&raw4); err != nil {
		t.Fatal(err)
	}
	if raw4 != (videoAllSlotsMask | statusComplete) {
		t.Fatalf("video 4 repaired status = %d, want %d", raw4, videoAllSlotsMask|statusComplete)
	}
}
