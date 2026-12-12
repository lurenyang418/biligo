package database

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newQueueDB(t *testing.T) (*DB, string) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.sqlite")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func TestAtomicTaskClaimAndDeduplicationAcrossConnections(t *testing.T) {
	ctx := context.Background()
	a, path := newQueueDB(t)
	b, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.ReadOnly {
		t.Fatal("known task queue migration reopened read-only")
	}
	if err := b.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	spec := TaskSpec{Type: "merge", DedupeKey: "path", Payload: []byte(`{"output":"path"}`)}
	id, err := a.EnqueueTask(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.Priority = 20
	same, err := b.EnqueueTask(ctx, spec)
	if err != nil || same != id {
		t.Fatalf("deduplication: id=%s err=%v", same, err)
	}
	spec.DedupeKey = "other"
	spec.Priority = 5
	low, err := a.EnqueueTask(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	priority, err := b.ClaimTask(ctx, []string{"merge"}, time.Minute)
	if err != nil || priority == nil || priority.ID != id {
		t.Fatalf("priority claim: %v %v", priority, err)
	}

	var wg sync.WaitGroup
	results := make(chan *Task, 2)
	for _, db := range []*DB{a, b} {
		wg.Go(func() {
			record, err := db.ClaimTask(ctx, []string{"merge"}, time.Minute)
			if err != nil {
				t.Error(err)
			}
			results <- record
		})
	}
	wg.Wait()
	close(results)
	count := 0
	for result := range results {
		if result != nil {
			if result.ID != low {
				t.Fatal("claimed an unexpected task")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("one ready task was claimed by %d workers", count)
	}
}

func TestTaskLeaseRecoveryFencesStaleWorker(t *testing.T) {
	ctx := context.Background()
	db, path := newQueueDB(t)
	id, err := db.EnqueueTask(ctx, TaskSpec{Type: "merge", DedupeKey: "ep", Payload: []byte(`{}`), MaxAttempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	old, err := db.ClaimTask(ctx, []string{"merge"}, time.Minute)
	if err != nil || old == nil {
		t.Fatal(err)
	}
	if err := db.UpdateTaskProgress(ctx, *old, 12, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec("UPDATE task_queue SET lease_until=0 WHERE public_id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RecoverExpiredTasks(ctx, 0); err != nil {
		t.Fatal(err)
	}
	next, err := db.ClaimTask(ctx, []string{"merge"}, time.Minute)
	if err != nil || next == nil || next.ID != id || next.Lease == old.Lease || next.Attempts != 2 {
		t.Fatalf("recovery: %v %v", next, err)
	}
	if err := db.FinishTask(ctx, *old, true, false, "", 0); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale completion: %v", err)
	}
	var done int64
	if err := db.SQL.QueryRow("SELECT progress_done FROM task_queue WHERE public_id=?", id).Scan(&done); err != nil || done != 12 {
		t.Fatalf("lost progress: %d %v", done, err)
	}
	ok, err := db.CancelTask(ctx, id, true)
	if err != nil || !ok {
		t.Fatalf("cancel running: %t %v", ok, err)
	}
	if keep, err := db.RenewTask(ctx, *next, time.Minute); keep || err != nil {
		t.Fatalf("heartbeat missed cancellation: %v %v", keep, err)
	}
	if err := db.FinishTask(ctx, *next, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.SQL.QueryRow("SELECT status FROM task_queue WHERE public_id=?", id).Scan(&status); err != nil || status != TaskCancelled {
		t.Fatalf("cancellation lost to completion: %s %v", status, err)
	}
}

func TestScheduleDueFavoriteWorkAcrossConnections(t *testing.T) {
	ctx := context.Background()
	a, path := newQueueDB(t)
	if err := a.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SQL.Exec(`INSERT INTO source(kind,external_key,name,path,enabled,meta_json) VALUES('favorite','42','fixture','fav',1,'{"f_id":42}')`); err != nil {
		t.Fatal(err)
	}
	b, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	now := time.Now()
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, db := range []*DB{a, b} {
		wg.Go(func() {
			n, err := db.ScheduleSourceScans(ctx, now, time.Minute, false)
			if err != nil {
				t.Error(err)
			}
			results <- n
		})
	}
	wg.Wait()
	close(results)
	sum := 0
	for n := range results {
		sum += n
	}
	if sum != 1 {
		t.Fatalf("scheduled %d copies of a due favorite", sum)
	}
	if err := a.SetTasksPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if n, err := b.ScheduleSourceScans(ctx, now.Add(2*time.Minute), time.Minute, false); err != nil || n != 0 {
		t.Fatalf("scheduled while paused: %d %v", n, err)
	}
	if job, err := b.ClaimTask(ctx, []string{SyncFavoriteTask}, time.Minute); err != nil || job != nil {
		t.Fatalf("claimed while paused: %v %v", job, err)
	}
	if n, err := b.ScheduleSourceScans(ctx, now.Add(2*time.Minute), time.Minute, true); err != nil || n != 1 {
		t.Fatalf("immediate refresh did not resume: %d %v", n, err)
	}
	var queued int
	if err := a.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=?", SyncFavoriteTask).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("refresh duplicated pending job: %d %v", queued, err)
	}
}
