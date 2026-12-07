package task

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/notification"
)

type taskHTTPFixture func(*http.Request) (*http.Response, error)

func (f taskHTTPFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestScanRoundQueuesAndRetriesOneNotification(t *testing.T) {
	ctx := t.Context()
	db, logger := workerFixture(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	for _, fid := range []int64{11, 22} {
		if _, err := db.CreateFavorite(ctx, fid, "fixture", "favorites", database.FavoriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	claim := func() database.Task {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.SyncFavoriteTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim scan: %v %v", job, err)
		}
		return *job
	}
	finish := func(job database.Task, success bool) {
		t.Helper()
		if err := db.FinishTask(ctx, job, success, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	finish(claim(), true)
	finish(claim(), true)
	if err := db.PatchNotificationConfig(ctx, []byte(`{
		"active_channel":"webhook","webhook_url":"https://fixture.test","enable_scan_notifications":true,
		"notification_min_videos":2,"notification_retry_count":2
	}`)); err != nil {
		t.Fatal(err)
	}
	if count, err := db.ScheduleSourceScans(ctx, time.Now(), time.Hour, true); err != nil || count != 2 {
		t.Fatalf("schedule two sources: %d %v", count, err)
	}
	save := func(job database.Task, id int32, bvid, title string) {
		t.Helper()
		video := bilibili.Video{BVID: bvid, Title: title}
		pages := []bilibili.Page{{CID: int64(id), Index: 1, Name: title}}
		if err := db.SaveSourceVideo(ctx, job, database.FavoriteKind, database.ScanSource{ID: id},
			bilibili.FavoriteVideo{BVID: bvid}, video, pages); err != nil {
			t.Fatal(err)
		}
	}
	first := claim()
	save(first, 1, "BVfirst", "新增甲")
	finish(first, false)
	firstRetry := claim()
	if first.ID != firstRetry.ID {
		t.Fatal("expected to resume the first scan")
	}
	save(firstRetry, 1, "BVfirst", "新增甲")
	finish(firstRetry, true)
	if err := db.QueueScanNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if job, err := db.ClaimTask(ctx, []string{database.SendScanNotificationTask}, time.Minute); err != nil || job != nil {
		t.Fatalf("notification queued before the round completed: %v %v", job, err)
	}
	if _, err := db.SQL.ExecContext(ctx, "DELETE FROM task_queue WHERE status='completed'"); err != nil {
		t.Fatal(err)
	}
	second := claim()
	save(second, 2, "BVsecond", "新增乙")
	finish(second, true)
	if err := db.QueueScanNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueueScanNotifications(ctx); err != nil {
		t.Fatal(err)
	}

	var jobID string
	if err := db.SQL.QueryRowContext(ctx, "SELECT public_id FROM task_queue WHERE task_type=?", database.SendScanNotificationTask).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	sender := notification.Sender{Transport: taskHTTPFixture(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		content := string(body)
		for _, expected := range []string{"scan_completion", "本轮新增 2 个视频", "新增甲", "新增乙"} {
			if !strings.Contains(content, expected) {
				t.Errorf("notification body missing %q: %s", expected, content)
			}
		}
		status := http.StatusNoContent
		if calls.Add(1) == 1 {
			status = http.StatusServiceUnavailable
		}
		return &http.Response{StatusCode: status}, nil
	})}
	worker := NewWorker(db, logger, map[string]Handler{
		database.SendScanNotificationTask: ScanNotificationHandler(db, sender),
	}, Options{Workers: 1, RetryDelay: 5 * time.Millisecond, PollInterval: 5 * time.Millisecond})
	stop := runTestWorker(t, worker)
	statusEventually(t, db, jobID, database.TaskCompleted)
	stop()
	stats, err := db.ScanNotificationStats(ctx)
	if err != nil || stats.Sent != 1 || stats.LastSent == nil || stats.Error != nil || calls.Load() != 2 {
		t.Fatalf("delivery stats = %+v, calls = %d, %v", stats, calls.Load(), err)
	}

	if count, err := db.ScheduleSourceScans(ctx, time.Now(), time.Hour, true); err != nil || count != 2 {
		t.Fatalf("schedule next round: %d %v", count, err)
	}
	job := claim()
	save(job, 1, "BVfirst", "Updated title")
	finish(job, true)
	job = claim()
	save(job, 2, "BVsecond", "Updated title")
	finish(job, true)
	if err := db.QueueScanNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if job, err := db.ClaimTask(ctx, []string{database.SendScanNotificationTask}, time.Minute); err != nil || job != nil {
		t.Fatalf("updates generated a notification: %v %v", job, err)
	}
}
