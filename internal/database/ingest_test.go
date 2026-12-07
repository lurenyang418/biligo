package database

import "testing"

func TestIngestListsUseCreationAndPersistedTaskTimes(t *testing.T) {
	db, path := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		ALTER TABLE task_queue DROP COLUMN download_average_speed;
		DELETE FROM biligo_schema_migrations WHERE version=?`, downloadAverageVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.ReadOnly {
		t.Fatal("pre-average database opened read-only")
	}
	if err := db.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO video(id,bvid,name,created_at,download_status) VALUES
			(1,'one','first','2026-12-01 10:00:00',0), (2,'two','second','2026-12-02 10:00:00',2147516415),
			(3,'three','third','2026-12-03 10:00:00',0);
		INSERT INTO page(id,video_id,pid) VALUES (1,1,1),(2,1,2),(3,3,1);
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,updated_at,max_attempts) VALUES
			(?,'{}','completed','old','1','2026-12-03 11:00:00',1),
			(?,'{}','failed','new','2','2026-12-04 09:00:00',1),
			(?,'{}','processing','running','3','2026-12-04 10:00:00',1);
	`, DownloadFavoritePageTask, RefreshDanmakuTask, DownloadFavoritePageTask); err != nil {
		t.Fatal(err)
	}
	latest, err := db.Ingests(ctx, false, 2)
	if err != nil || len(latest) != 2 || latest[0].VideoID != 3 || latest[0].Status != "pending" || latest[1].VideoID != 2 {
		t.Fatalf("latest entries: %+v (%v)", latest, err)
	}
	recent, err := db.Ingests(ctx, true, 10)
	if err != nil || len(recent) != 2 || recent[0].VideoID != 1 || recent[0].Status != "failed" ||
		recent[0].IngestedAt != "2026-12-04 17:00:00" || recent[1].VideoID != 2 || recent[1].Status != "success" {
		t.Fatalf("recent entries: %+v (%v)", recent, err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE task_queue SET task_type=?,download_average_speed=12345 WHERE public_id='new'", DownloadFavoritePageTask); err != nil {
		t.Fatal(err)
	}
	recent, err = db.Ingests(ctx, true, 10)
	if err != nil || len(recent) != 2 || recent[0].Speed == nil || *recent[0].Speed != 12345 || recent[1].Speed != nil {
		t.Fatalf("stored averages: %+v (%v)", recent, err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		UPDATE task_queue SET transfer_bytes=100,transfer_nanos=1000000000 WHERE public_id='old';
		UPDATE task_queue SET transfer_bytes=900,transfer_nanos=3000000000 WHERE public_id='new';
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key,updated_at,max_attempts,transfer_bytes,transfer_nanos)
		VALUES(?,'{}','completed','superseded','1','2026-12-01 00:00:00',1,999999,1);
	`, DownloadFavoritePageTask); err != nil {
		t.Fatal(err)
	}
	recent, err = db.Ingests(ctx, true, 10)
	if err != nil || len(recent) != 2 || recent[0].Speed == nil || *recent[0].Speed != 250 {
		t.Fatalf("weighted average should use the latest task for each page: %+v (%v)", recent, err)
	}
	latest, err = db.Ingests(ctx, false, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range latest {
		if item.Speed != nil {
			t.Fatalf("creation event should have no transfer sample: %+v", item)
		}
	}
}
