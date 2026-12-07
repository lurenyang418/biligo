package database

import (
	"testing"
	"time"
)

func TestSubmissionSeasonAllocationKeepsLegacyAndExistingNumbers(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	db.LegacyCatalog = true
	if _, err := db.SQL.ExecContext(ctx, `CREATE TABLE collection_season_mapping(id INTEGER PRIMARY KEY,collection_id INTEGER,up_mid INTEGER,season_id INTEGER);
		INSERT INTO collection_season_mapping VALUES(1,102,42,7),(2,101,99,1);
		INSERT INTO submission(id,upper_id,upper_name,enabled) VALUES(1,42,'Uploader',1);
		INSERT INTO video(id,bvid,name,submission_id,season_id,pubtime) VALUES
			(1,'BV1abcdefgh2','Earlier',1,'101','2024-01-01 00:00:00'),
			(2,'BV1abcdefgh3','Imported',1,'102','2024-03-01 00:00:00');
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
	check("101", 8)
	check("102", 7)
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name,submission_id,season_id,pubtime)
		VALUES(3,'BV1abcdefgh4','Old publication found later',1,'103','2020-01-01 00:00:00');
		INSERT INTO page(video_id,pid,cid) VALUES(3,1,11)`); err != nil {
		t.Fatal(err)
	}
	if err := db.PrepareSubmissionSeasons(ctx, *job, 1); err != nil {
		t.Fatal(err)
	}
	check("101", 8)
	check("102", 7)
	check("103", 9)
}
