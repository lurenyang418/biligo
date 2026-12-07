package task

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"biligo/internal/database"
)

func workerFixture(t *testing.T) (*database.DB, *slog.Logger) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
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
	return db, slog.New(slog.NewTextHandler(io.Discard, nil))
}

func statusEventually(t *testing.T, db *database.DB, id, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var status string
	for ctx.Err() == nil {
		err := db.SQL.QueryRowContext(ctx, "SELECT status FROM task_queue WHERE public_id=?", id).Scan(&status)
		if err == nil && status == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("status = %s, want %s", status, want)
}

func runTestWorker(t *testing.T, w *Worker) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func TestWorkerRecoversPanicAndRetries(t *testing.T) {
	db, logger := workerFixture(t)
	id, err := db.EnqueueTask(context.Background(), database.TaskSpec{Type: "test", DedupeKey: "one", Payload: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	handlers := map[string]Handler{"test": func(ctx context.Context, t database.Task, report func(int64, int64) error) error {
		if attempts.Add(1) == 1 {
			panic("fixture")
		}
		return report(12, 12)
	}}
	w := NewWorker(db, logger, handlers, Options{Workers: 2, RetryDelay: 10 * time.Millisecond, PollInterval: 5 * time.Millisecond})
	runTestWorker(t, w)
	statusEventually(t, db, id, database.TaskCompleted)
	var progress, retries int
	if err := db.SQL.QueryRow("SELECT progress_done,retry_count FROM task_queue WHERE public_id=?", id).Scan(&progress, &retries); err != nil ||
		progress != 12 || retries != 1 || attempts.Load() != 2 {
		t.Fatalf("retry result %d %d %d: %v", progress, retries, attempts.Load(), err)
	}
}

func TestWorkerShutdownKeepsTaskResumable(t *testing.T) {
	db, logger := workerFixture(t)
	id, err := db.EnqueueTask(context.Background(), database.TaskSpec{Type: "test", DedupeKey: "one", Payload: []byte(`{}`), MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	worker := NewWorker(db, logger, map[string]Handler{"test": func(ctx context.Context, _ database.Task, report func(int64, int64) error) error {
		if err := report(1, 2); err != nil {
			return err
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}, Options{})
	stop := runTestWorker(t, worker)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	stop()
	statusEventually(t, db, id, database.TaskPending)
	restarted := NewWorker(db, logger, map[string]Handler{"test": func(_ context.Context, _ database.Task, report func(int64, int64) error) error {
		return report(2, 2)
	}}, Options{})
	runTestWorker(t, restarted)
	statusEventually(t, db, id, database.TaskCompleted)
}

func TestWorkerCancelsRunningHandlerAndEnforcesRetryLimit(t *testing.T) {
	for _, tc := range []struct {
		name, status  string
		requestCancel bool
	}{
		{"running cancellation", database.TaskCancelled, true},
		{"execution timeout", database.TaskFailed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, logger := workerFixture(t)
			ctx := context.Background()
			id, err := db.EnqueueTask(ctx, database.TaskSpec{Type: "test", DedupeKey: "job", Payload: []byte(`{}`), MaxAttempts: 1})
			if err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{}, 1)
			worker := NewWorker(db, logger, map[string]Handler{"test": func(ctx context.Context, _ database.Task, _ func(int64, int64) error) error {
				started <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			}}, Options{Workers: 1, Lease: 900 * time.Millisecond, PollInterval: 10 * time.Millisecond,
				ExecutionTimeout: 500 * time.Millisecond})
			runTestWorker(t, worker)
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("worker did not start")
			}
			if tc.requestCancel {
				ok, err := db.CancelTask(ctx, id, true)
				if err != nil || !ok {
					t.Fatalf("cancel running task: %v %v", ok, err)
				}
			}
			statusEventually(t, db, id, tc.status)
		})
	}
}

func TestPauseStopsActiveHandlerWithoutConsumingAttempt(t *testing.T) {
	db, logger := workerFixture(t)
	ctx := context.Background()
	id, err := db.EnqueueTask(ctx, database.TaskSpec{Type: "test", DedupeKey: "pause", Payload: []byte(`{}`), MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	var runs atomic.Int32
	w := NewWorker(db, logger, map[string]Handler{"test": func(ctx context.Context, _ database.Task, report func(int64, int64) error) error {
		if runs.Add(1) > 1 {
			return report(2, 2)
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}, Options{Workers: 1, Lease: 900 * time.Millisecond, PollInterval: 5 * time.Millisecond})
	runTestWorker(t, w)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	if err := db.SetTasksPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	statusEventually(t, db, id, database.TaskPending)
	var attempts, retries int
	if err := db.SQL.QueryRow("SELECT attempts,retry_count FROM task_queue WHERE public_id=?", id).Scan(&attempts, &retries); err != nil ||
		attempts != 0 || retries != 0 || runs.Load() != 1 {
		t.Fatalf("pause consumed attempt: %d attempts, %d retries, %d runs, %v", attempts, retries, runs.Load(), err)
	}
	if err := db.SetTasksPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	statusEventually(t, db, id, database.TaskCompleted)
}
