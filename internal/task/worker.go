// Package task executes persistent tasks with bounded concurrency and leases.
package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

type Handler func(context.Context, database.Task, func(done, total int64) error) error

type Options struct {
	Workers                                           int
	Lease, PollInterval, ExecutionTimeout, RetryDelay time.Duration
}

type Worker struct {
	db       *database.DB
	log      *slog.Logger
	handlers map[string]Handler
	options  Options
}

func NewWorker(db *database.DB, logger *slog.Logger, handlers map[string]Handler, options Options) *Worker {
	if options.Workers <= 0 {
		options.Workers = 2
	}
	if options.Lease < 300*time.Millisecond {
		options.Lease = 30 * time.Second
	}
	if options.PollInterval <= 0 {
		options.PollInterval = 500 * time.Millisecond
	}
	if options.ExecutionTimeout <= 0 {
		options.ExecutionTimeout = 2 * time.Hour
	}
	if options.RetryDelay <= 0 {
		options.RetryDelay = time.Second
	}
	return &Worker{db: db, log: logger, handlers: maps.Clone(handlers), options: options}
}

// Run blocks until the parent is cancelled and all handlers have returned.
// Handlers must respect their context and tolerate repeat execution.
func (w *Worker) Run(ctx context.Context) {
	types := slices.Sorted(maps.Keys(w.handlers))
	if len(types) == 0 || w.db.ReadOnly {
		return
	}
	var group sync.WaitGroup
	group.Go(func() {
		timer := time.NewTicker(w.options.Lease / 3)
		defer timer.Stop()
		for ctx.Err() == nil {
			if err := w.db.RecoverExpiredTasks(ctx, w.options.RetryDelay); err != nil && ctx.Err() == nil {
				w.log.Error("recover expired tasks", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	})
	w.claimLoop(ctx, types)
	group.Wait()
}

func (w *Worker) claimLoop(ctx context.Context, types []string) {
	var running sync.WaitGroup
	defer running.Wait()
	finished := make(chan struct{}, w.options.Workers)
	active := 0
	for ctx.Err() == nil {
		if active == w.options.Workers {
			select {
			case <-ctx.Done():
				return
			case <-finished:
				active--
			}
			continue
		}
		record, err := w.db.ClaimTask(ctx, types, w.options.Lease)
		if err != nil && ctx.Err() == nil {
			w.log.Error("claim task", "error", err)
		}
		if record != nil {
			active++
			running.Go(func() {
				defer func() { finished <- struct{}{} }()
				w.execute(ctx, *record)
			})
			continue
		}
		timer := time.NewTimer(w.options.PollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-finished:
			timer.Stop()
			active--
		case <-timer.C:
		}
	}
}

func (w *Worker) execute(parent context.Context, record database.Task) {
	started := time.Now()
	w.log.Info("task started", "task_id", record.ID, "task_type", record.Type, "attempt", record.Attempts)
	ctx, cancel := context.WithTimeout(parent, w.options.ExecutionTimeout)
	defer cancel()
	var paused atomic.Bool
	handlerDone, heartbeatDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(min(w.options.Lease/3, 2*time.Second))
		defer ticker.Stop()
		for {
			select {
			case <-handlerDone:
				return
			case <-ticker.C:
				renewCtx, stop := context.WithTimeout(context.Background(), w.options.Lease/3)
				keepRunning, err := w.db.RenewTask(renewCtx, record, w.options.Lease)
				stop()
				if errors.Is(err, database.ErrTaskPaused) {
					paused.Store(true)
					cancel()
					continue
				}
				if err != nil {
					cancel()
					w.log.Warn("task lease renewal failed", "task_id", record.ID, "error", err)
					return
				}
				if !keepRunning {
					cancel()
				}
			}
		}
	}()
	err := executeHandler(ctx, record, w.handlers[record.Type], func(done, total int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return w.db.UpdateTaskProgress(ctx, record, done, total)
	})
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	close(handlerDone)
	<-heartbeatDone

	interrupted := err != nil && (paused.Load() || parent.Err() != nil && errors.Is(err, context.Canceled))
	message := ""
	var delay time.Duration
	if (record.Type == database.DeleteVideoTask || record.Type == database.DeleteSourceTask) && errors.Is(err, database.ErrVideoDownloadActive) {
		interrupted = true
		delay = w.options.RetryDelay
	}
	if err != nil && !interrupted {
		message = "task execution failed"
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			message = "task execution timed out"
		case errors.Is(err, bilibili.ErrChargeAccess):
			message = bilibili.ErrChargeAccess.Error()
		case errors.Is(err, bilibili.ErrEpisodeAccess):
			message = bilibili.ErrEpisodeAccess.Error()
		case errors.Is(err, bilibili.ErrCredential):
			message = bilibili.ErrCredential.Error()
		}
		delay = w.options.RetryDelay * time.Duration(1<<min(record.Attempts-1, 6))
		w.log.Warn(message, "task_id", record.ID, "task_type", record.Type, "error", err)
	}
	finishCtx, finish := context.WithTimeout(context.Background(), w.options.Lease/3)
	defer finish()
	if finishErr := w.db.FinishTask(finishCtx, record, err == nil, interrupted, message, delay); finishErr != nil {
		w.log.Warn("finish task", "task_id", record.ID, "error", finishErr)
	} else if err == nil {
		w.log.Info("task completed", "task_id", record.ID, "task_type", record.Type, "duration_ms", time.Since(started).Milliseconds())
	}
}

func executeHandler(ctx context.Context, record database.Task, handler Handler, report func(done, total int64) error) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("task handler panicked: %s", record.Type)
		}
	}()
	return handler(ctx, record, report)
}
