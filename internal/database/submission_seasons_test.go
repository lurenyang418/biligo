package database

import (
	"testing"
	"time"
)

func TestSubmissionSeasonAllocationKeepsExistingNumbers(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,enabled,meta_json) VALUES(1,'submission','42','Uploader',1,'{"upper_id":42}');
		INSERT INTO video(id,bvid,name,source_id,season_id,pubtime) VALUES
			(1,'BV1abcdefgh2','Earlier',1,'101','2024-01-01 00:00:00'),
			(2,'BV1abcdefgh3','Later',1,'102','2024-03-01 00:00:00');
		INSERT INTO page(video_id,pid,cid) VALUES(1,1,10),(2,1,12);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ScheduleSourceScans(ctx, time.Now(), time.Minute, true); err != nil {
		t.Fatal(err)
	}
	job, err := db.ClaimTask(ctx, []string{SyncSubmissionTask}, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim: %v (%v)", job, err)
	}
	check := func(key string, want int) {
		t.Helper()
		var got int
		err := db.SQL.QueryRowContext(ctx, "SELECT season_number FROM biligo_submission_seasons WHERE submission_id=1 AND season_key=?", key).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("season %s = %d, want %d (%v)", key, got, want, err)
		}
	}
	if err := db.PrepareSubmissionSeasons(ctx, *job, 1); err != nil {
		t.Fatal(err)
	}
	check("101", 1)
	check("102", 2)
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name,source_id,season_id,pubtime)
		VALUES(3,'BV1abcdefgh4','Old publication found later',1,'103','2020-01-01 00:00:00');
		INSERT INTO page(video_id,pid,cid) VALUES(3,1,11)`); err != nil {
		t.Fatal(err)
	}
	if err := db.PrepareSubmissionSeasons(ctx, *job, 1); err != nil {
		t.Fatal(err)
	}
	check("101", 1)
	check("102", 2)
	check("103", 3)
}
