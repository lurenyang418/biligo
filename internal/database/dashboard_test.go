package database

import (
	"testing"
	"time"
)

func TestDashboardSummarizesSourcesAndScans(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 16, 30, 0, 0, time.UTC)
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO favorite(f_id,enabled) VALUES (12,1),(13,0);
		INSERT INTO watch_later(enabled) VALUES (1),(0);
		INSERT INTO video_source(type,enabled) VALUES (1,1),(2,0),(3,1);
		INSERT INTO video(bvid,name,created_at) VALUES ('old','old','2026-11-26 23:59:59'),
			('first','first','2026-11-27 00:00:00'),('today','today','2026-12-03 00:00:00'),
			('future','future','2026-12-04 00:00:00');
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ScheduleSourceScans(ctx, now, time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET status='completed',updated_at='2026-12-03 16:00:00' WHERE task_type=?`, SyncFavoriteTask); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET status='processing',lease_until=? WHERE task_type=?`, now.Add(time.Minute).UnixMilli(), SyncBangumiTask); err != nil {
		t.Fatal(err)
	}
	got, err := db.Dashboard(ctx, now, true)
	if err != nil {
		t.Fatal(err)
	}
	if !got.EnableWatchLater || got.TotalWatchLater != 2 || got.EnabledBangumi != 1 || got.TotalPugv != 1 {
		t.Fatalf("unexpected source totals: %+v", got)
	}
	status := got.MonitoringStatus
	if status.TotalSources != 5 || status.ActiveSources != 3 || status.InactiveSources != 2 || !status.IsScanning {
		t.Fatalf("unexpected monitoring status: %+v", status)
	}
	if status.LastScanTime == nil || *status.LastScanTime != "2026-12-03T16:00:00Z" ||
		status.NextScanTime == nil || *status.NextScanTime != "2026-12-03T17:30:00Z" {
		t.Fatalf("unexpected scan times: %+v", status)
	}
	if days := got.VideosByDay; len(days) != 7 || days[0] != (DayCount{"2026-11-27", 1}) ||
		days[1] != (DayCount{"2026-11-28", 0}) || days[6] != (DayCount{"2026-12-03", 1}) {
		t.Fatalf("unexpected daily counts: %+v", days)
	}
}
