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
		INSERT INTO source(id,kind,external_key,name,enabled,meta_json,last_scan_ms,no_update_streak,last_scan_task_id) VALUES
			(1,'favorite','42','New favorite',1,'{"f_id":42}',0,0,''),
			(2,'collection','44:43:1','Collection',1,'{"s_id":43,"m_id":44,"collection_type":1}',?,0,'old-task'),
			(3,'submission','45','Submission in cooldown',1,'{"upper_id":45}',?,2,'old-sub'),
			(4,'watch_later','default','稍后再看',1,'{}',0,0,'')`,
		now.Add(-time.Hour).UnixMilli(), now.UnixMilli()); err != nil {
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
		err := conn.SQL.QueryRowContext(ctx, "SELECT no_update_streak FROM source WHERE kind=? AND id=?", string(kind), id).Scan(&got)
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
