package database

import (
	"errors"
	"testing"
	"time"
)

func TestDownloadProgressUpgradesExistingQueueAndResetsOnReclaim(t *testing.T) {
	ctx := t.Context()
	before, path := newQueueDB(t)
	if err := before.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := before.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','42','fixture','favorites',1,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,source_id) VALUES(1,'BV1abcdefgh2','fixture video',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'part one');
	`); err != nil {
		t.Fatal(err)
	}
	taskID, err := before.QueuePageDownload(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{DownloadFavoritePageTask}
	job, err := before.ClaimTask(ctx, kinds, time.Minute)
	if err != nil || job == nil || job.ID != taskID {
		t.Fatalf("claim existing download: %+v (%v)", job, err)
	}
	if err := before.UpdateTaskProgress(ctx, *job, 40, 100); err != nil {
		t.Fatal(err)
	}
	// Reconstruct the pre-upgrade table, preserving its active job and lease.
	if _, err := before.SQL.ExecContext(ctx, `
		ALTER TABLE task_queue DROP COLUMN attempt_started_at;
		ALTER TABLE task_queue DROP COLUMN download_phase;
		ALTER TABLE task_queue DROP COLUMN download_filename;
		ALTER TABLE task_queue DROP COLUMN download_speed;
		ALTER TABLE task_queue DROP COLUMN download_sample_at;
		DELETE FROM biligo_schema_migrations WHERE version=?;
	`, downloadProgressVersion); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if after.ReadOnly {
		t.Fatal("the existing queue opened read-only")
	}
	if err := after.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	read := func() ActiveDownload {
		t.Helper()
		items, err := after.ActivePageDownloads(ctx)
		if err != nil || len(items) != 1 {
			t.Fatalf("read active download: %+v (%v)", items, err)
		}
		return items[0]
	}
	if item := read(); item.Done != 40 || item.Total != 100 || item.Speed != 0 || item.ETA != nil {
		t.Fatalf("migration changed active download: %+v", item)
	}
	progress := DownloadTransferProgress{Phase: "下载中", FileName: "fixture.mp4", Done: 60, Total: 100, Speed: 15}
	if err := after.UpdateDownloadProgress(ctx, *job, progress); err != nil {
		t.Fatal(err)
	}
	if item := read(); item.Speed != 15 || item.ETA == nil || *item.ETA != 3 || item.StartedAt == "" {
		t.Fatalf("active transfer sample: %+v", item)
	}
	if _, err := after.SQL.ExecContext(ctx, `UPDATE task_queue SET download_sample_at=? WHERE public_id=?`,
		time.Now().Add(-10*time.Second).UnixMilli(), taskID); err != nil {
		t.Fatal(err)
	}
	if item := read(); item.Done != 60 || item.Speed != 0 || item.ETA != nil {
		t.Fatalf("stalled download still has a rate: %+v", item)
	}
	if err := after.FinishTask(ctx, *job, false, true, "", 0); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := after.ClaimTask(ctx, kinds, time.Minute)
	if err != nil || reclaimed == nil || reclaimed.ID != taskID || reclaimed.Lease == job.Lease {
		t.Fatalf("reclaim download: %+v (%v)", reclaimed, err)
	}
	if err := after.UpdateDownloadProgress(ctx, *job, progress); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old lease write: %v", err)
	}
	if item := read(); item.Done != 0 || item.Total != 0 || item.Speed != 0 || item.ETA != nil || item.Phase != "准备下载" {
		t.Fatalf("reclaimed download is displaying a previous attempt: %+v", item)
	}
}
