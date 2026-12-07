package database

import (
	"encoding/json"
	"testing"
	"time"

	"biligo/internal/bilibili"
)

func TestAdaptiveSourceScansRotateAndTrackNewVideos(t *testing.T) {
	ctx := t.Context()
	db, path := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		legacyScanStrategyKey: json.RawMessage(`{"batch_size":1,"adaptive_enabled":true,"adaptive_max_hours":2}`),
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO favorite(id,f_id,name,enabled) VALUES(1,42,'New favorite',1);
		INSERT INTO collection(id,s_id,m_id,type,name,enabled) VALUES(2,43,44,1,'Collection',1);
		INSERT INTO submission(id,upper_id,upper_name,enabled,last_scan_at,next_scan_at)
			VALUES(3,45,'Submission in legacy cooldown',1,?,?);
		INSERT INTO watch_later(id,enabled) VALUES(4,1);`,
		timeField(now.Unix()), timeField(now.Add(time.Hour).Unix())); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "INSERT INTO biligo_source_scan_state VALUES('collection',2,?,0,'old-task')", now.Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	kinds := []string{SyncFavoriteTask, SyncCollectionTask, SyncSubmissionTask}
	schedule := func(conn *DB, at time.Time, immediate bool, want int) {
		t.Helper()
		if got, err := conn.ScheduleSourceScans(ctx, at, time.Minute, immediate); err != nil || got != want {
			t.Fatalf("scheduled %d, want %d (%v)", got, want, err)
		}
	}
	claim := func(conn *DB, want string) Task {
		t.Helper()
		job, err := conn.ClaimTask(ctx, kinds, time.Minute)
		if err != nil || job == nil || job.Type != want {
			t.Fatalf("claim = %v, want %s (%v)", job, want, err)
		}
		return *job
	}
	finish := func(conn *DB, job Task, kind ScanSourceKind, id int32, wantStreak int) {
		t.Helper()
		for range 2 {
			if err := conn.FinishSourceScan(ctx, job, kind, id, 0); err != nil {
				t.Fatal(err)
			}
		}
		if err := conn.FinishTask(ctx, job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
		var got int
		err := conn.SQL.QueryRowContext(ctx, "SELECT no_update_streak FROM biligo_source_scan_state WHERE source_kind=? AND source_id=?", kind, id).Scan(&got)
		if err != nil || got != wantStreak {
			t.Fatalf("streak = %d, want %d (%v)", got, wantStreak, err)
		}
	}
	schedule(db, now, false, 2) // New favorite and regular watch-later.
	job := claim(db, SyncFavoriteTask)
	finish(db, job, FavoriteKind, 1, 1)

	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	schedule(reopened, now.Add(time.Minute), false, 2) // Favorite has a three-minute cooldown.
	job = claim(reopened, SyncCollectionTask)
	finish(reopened, job, CollectionKind, 2, 1)
	schedule(reopened, now.Add(2*time.Minute), false, 1) // Only watch-later is eligible.

	schedule(reopened, now.Add(3*time.Minute+time.Second), false, 2)
	job = claim(reopened, SyncFavoriteTask)
	item := bilibili.FavoriteVideo{BVID: "BV1abcdefgh2", PublishedAt: 100, FavoritedAt: 100}
	if err := reopened.SaveSourceVideo(ctx, job, FavoriteKind, ScanSource{ID: 1}, item,
		bilibili.Video{BVID: item.BVID, Title: "New upload"}, []bilibili.Page{{Index: 1, CID: 42}}); err != nil {
		t.Fatal(err)
	}
	finish(reopened, job, FavoriteKind, 1, 0)

	schedule(reopened, now.Add(4*time.Minute), true, 4) // Manual refresh bypasses the limits.
}

func TestAdaptiveScanDelayHonorsBaseAndCap(t *testing.T) {
	for _, tc := range []struct {
		base        time.Duration
		streak, cap int
		want        time.Duration
	}{
		{20 * time.Minute, 0, 24, 20 * time.Minute},
		{20 * time.Minute, 1, 24, time.Hour},
		{20 * time.Minute, 3, 2, 2 * time.Hour},
		{4 * time.Hour, 4, 2, 4 * time.Hour},
	} {
		if got := adaptiveScanDelay(tc.base, tc.streak, tc.cap); got != tc.want {
			t.Fatalf("delay(%+v) = %s", tc, got)
		}
	}
}
