package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const taskQueueVersion = "task-queue-v1"
const downloadProgressVersion = "download-progress-v1"
const downloadAverageVersion = "download-average-v1"
const downloadSamplesVersion = "download-samples-v1"

const (
	TaskPending    = "pending"
	TaskProcessing = "processing"
	TaskCompleted  = "completed"
	TaskFailed     = "failed"
	TaskCancelled  = "cancelled"
)

var (
	ErrQueueReadOnly = errors.New("task queue is read-only until legacy migration is available")
	ErrLeaseLost     = errors.New("task lease is no longer owned")
)

func (db *DB) InitializeTaskQueue(ctx context.Context) error {
	if db.ReadOnly {
		return nil
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS task_queue (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_type TEXT NOT NULL, task_data TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','processing','completed','failed','cancelled')),
			retry_count INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
			public_id TEXT NOT NULL UNIQUE, dedupe_key TEXT NOT NULL,
			priority INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0, max_attempts INTEGER NOT NULL,
			available_at INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, lease_token TEXT,
			cancel_requested INTEGER NOT NULL DEFAULT 0,
			progress_done INTEGER NOT NULL DEFAULT 0, progress_total INTEGER NOT NULL DEFAULT -1,
			last_error TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS task_queue_active_dedupe ON task_queue(task_type,dedupe_key)
			WHERE status IN ('pending','processing')`,
		`CREATE INDEX IF NOT EXISTS task_queue_history_key ON task_queue(task_type,dedupe_key)`,
		`CREATE INDEX IF NOT EXISTS task_queue_claim ON task_queue(status,priority DESC,available_at,id)`,
		`CREATE INDEX IF NOT EXISTS task_queue_lease ON task_queue(lease_until) WHERE status='processing'`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize task queue: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO biligo_schema_migrations(version) VALUES (?)", taskQueueVersion); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, downloadProgressVersion, `
		ALTER TABLE task_queue ADD COLUMN attempt_started_at INTEGER;
		ALTER TABLE task_queue ADD COLUMN download_phase TEXT NOT NULL DEFAULT '';
		ALTER TABLE task_queue ADD COLUMN download_filename TEXT NOT NULL DEFAULT '';
		ALTER TABLE task_queue ADD COLUMN download_speed INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE task_queue ADD COLUMN download_sample_at INTEGER;
	`); err != nil {
		return fmt.Errorf("initialize download progress: %w", err)
	}
	if err := applyCatalogMigration(ctx, tx, downloadAverageVersion,
		"ALTER TABLE task_queue ADD COLUMN download_average_speed INTEGER"); err != nil {
		return fmt.Errorf("initialize download average speed: %w", err)
	}
	if err := applyCatalogMigration(ctx, tx, downloadSamplesVersion, "ALTER TABLE task_queue ADD COLUMN transfer_bytes INTEGER; ALTER TABLE task_queue ADD COLUMN transfer_nanos INTEGER"); err != nil {
		return err
	}
	return tx.Commit()
}

type TaskSpec struct {
	Type, DedupeKey       string
	Payload               json.RawMessage
	Priority, MaxAttempts int
}

type Task struct {
	ID       string
	Type     string
	Payload  json.RawMessage
	Lease    string
	Attempts int
}

func (db *DB) EnqueueTask(ctx context.Context, spec TaskSpec) (string, error) {
	if db.ReadOnly {
		return "", ErrQueueReadOnly
	}
	return enqueueTask(ctx, db.SQL, spec)
}

type taskQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func enqueueTask(ctx context.Context, query taskQueryer, spec TaskSpec) (string, error) {
	if spec.Type == "" || spec.DedupeKey == "" || !json.Valid(spec.Payload) {
		return "", errors.New("invalid task specification")
	}
	if spec.MaxAttempts <= 0 {
		spec.MaxAttempts = 3
	}
	candidate := rand.Text()
	var id string
	// The conflict target is the partial index, so terminal tasks do not
	// prevent a later explicit request with the same key.
	err := query.QueryRowContext(ctx, `INSERT INTO task_queue(task_type,task_data,public_id,dedupe_key,priority,max_attempts,status)
		VALUES(?,?,?,?,?,?,'pending')
		ON CONFLICT(task_type,dedupe_key) WHERE status IN ('pending','processing')
		DO UPDATE SET priority=max(priority,excluded.priority)
		RETURNING public_id`, spec.Type, string(spec.Payload), candidate, spec.DedupeKey, spec.Priority, spec.MaxAttempts).Scan(&id)
	return id, err
}

const downloadClaimCTE = `WITH active_media AS MATERIALIZED (
	SELECT p.video_id, count(*) AS pages FROM task_queue AS t
	JOIN page AS p ON p.id=CAST(t.dedupe_key AS INTEGER)
	WHERE t.task_type='` + DownloadFavoritePageTask + `' AND t.status='processing' AND t.lease_until>?
	GROUP BY p.video_id
), download_limits AS MATERIALIZED (` + downloadLimitsSQL + `) `

const downloadClaimJoin = `LEFT JOIN page AS candidate_page ON
	queued.task_type='` + DownloadFavoritePageTask + `' AND candidate_page.id=CAST(queued.dedupe_key AS INTEGER)`

const downloadClaimFilter = `AND (candidate_page.id IS NULL OR (
		COALESCE((SELECT pages FROM active_media WHERE video_id=candidate_page.video_id),0)<(SELECT pages FROM download_limits)
		AND (EXISTS(SELECT 1 FROM active_media WHERE video_id=candidate_page.video_id)
		     OR (SELECT count(*) FROM active_media)<(SELECT videos FROM download_limits))
	))`

func (db *DB) ClaimTask(ctx context.Context, types []string, lease time.Duration) (*Task, error) {
	if db.ReadOnly || len(types) == 0 {
		return nil, nil
	}
	if lease <= 0 {
		return nil, errors.New("task lease duration must be positive")
	}
	now := time.Now().UnixMilli()
	token := rand.Text()
	args := []any{token, now + lease.Milliseconds(), now, now}
	for _, kind := range types {
		args = append(args, kind)
	}
	args = append(args, now)
	var task Task
	var payload string
	var cte, join, filter string
	if slices.Contains(types, DownloadFavoritePageTask) {
		cte, join, filter = downloadClaimCTE, downloadClaimJoin, downloadClaimFilter
		args = append([]any{now}, args...)
	}
	err := db.SQL.QueryRowContext(ctx, cte+`UPDATE task_queue SET status='processing', attempts=attempts+1,
		lease_token=?,lease_until=?,attempt_started_at=?,updated_at=CURRENT_TIMESTAMP,
		progress_done=CASE WHEN task_type='`+DownloadFavoritePageTask+`' THEN 0 ELSE progress_done END,
		progress_total=CASE WHEN task_type='`+DownloadFavoritePageTask+`' THEN -1 ELSE progress_total END,
		download_phase='',download_filename='',download_speed=0,download_sample_at=NULL
		WHERE id = (SELECT queued.id FROM task_queue AS queued `+join+`
			WHERE queued.status='pending' AND queued.available_at <= ? AND NOT (`+pauseSQL+`)
			AND queued.task_type IN (`+strings.Repeat("?,", len(types)-1)+`?) `+filter+`
			ORDER BY queued.priority DESC,queued.id LIMIT 1) AND status='pending' AND available_at <= ?
		RETURNING public_id,task_type,task_data,attempts`, args...).Scan(&task.ID, &task.Type, &payload, &task.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task.Lease, task.Payload = token, json.RawMessage(payload)
	return &task, nil
}

// RenewTask returns false if a cancellation was requested. The worker still
// owns the lease and must stop its handler before committing cancellation.
func (db *DB) RenewTask(ctx context.Context, task Task, lease time.Duration) (bool, error) {
	now := time.Now().UnixMilli()
	var cancelled, paused bool
	err := db.SQL.QueryRowContext(ctx, `UPDATE task_queue SET lease_until=?,updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND lease_token=? AND status='processing' AND lease_until>?
		RETURNING cancel_requested, `+pauseSQL, now+lease.Milliseconds(), task.ID, task.Lease, now).Scan(&cancelled, &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrLeaseLost
	}
	if err == nil && paused && !cancelled {
		return false, ErrTaskPaused
	}
	return !cancelled, err
}

func (db *DB) UpdateTaskProgress(ctx context.Context, task Task, done, total int64) error {
	if done < 0 || total < -1 || total >= 0 && done > total {
		return errors.New("invalid task progress")
	}
	result, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET progress_done=?,progress_total=?,updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND lease_token=? AND status='processing' AND lease_until>? AND cancel_requested=0`,
		done, total, task.ID, task.Lease, time.Now().UnixMilli())
	return requireOwned(result, err)
}

func (db *DB) FinishTask(ctx context.Context, task Task, success, interrupted bool, message string, delay time.Duration) error {
	now := time.Now().UnixMilli()
	result, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET status=CASE
		WHEN cancel_requested=1 THEN 'cancelled' WHEN ? THEN 'pending'
		WHEN ? THEN 'completed' WHEN attempts>=max_attempts THEN 'failed' ELSE 'pending' END,
		attempts=CASE WHEN ? AND cancel_requested=0 THEN attempts-1 ELSE attempts END,
		retry_count=retry_count+CASE WHEN NOT (? OR ? OR cancel_requested=1) THEN 1 ELSE 0 END,
		last_error=?,available_at=?,lease_token=NULL,lease_until=NULL,updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND lease_token=? AND status='processing' AND lease_until>?`,
		interrupted, success, interrupted, success, interrupted, message, now+delay.Milliseconds(), task.ID, task.Lease, now)
	return requireOwned(result, err)
}

func requireOwned(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err == nil && updated == 0 {
		return ErrLeaseLost
	}
	return err
}

func (db *DB) RecoverExpiredTasks(ctx context.Context, backoff time.Duration) error {
	if db.ReadOnly {
		return nil
	}
	now := time.Now().UnixMilli()
	_, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET status=CASE
		WHEN cancel_requested=1 THEN 'cancelled' WHEN attempts>=max_attempts THEN 'failed' ELSE 'pending' END,
		retry_count=retry_count+CASE WHEN cancel_requested=1 THEN 0 ELSE 1 END,
		available_at=?,lease_token=NULL,lease_until=NULL,last_error='worker lease expired',updated_at=CURRENT_TIMESTAMP
		WHERE status='processing' AND lease_until <= ?`, now+backoff.Milliseconds(), now)
	return err
}

func (db *DB) CancelTask(ctx context.Context, id string, includeRunning bool) (bool, error) {
	if db.ReadOnly {
		return false, ErrQueueReadOnly
	}
	result, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET cancel_requested=1,
		status=CASE WHEN status='pending' THEN 'cancelled' ELSE status END,updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND cancel_requested=0 AND (status='pending' OR (? AND status='processing'))`, id, includeRunning)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n != 0, err
}

type QueueEntry struct {
	ID, Type, Status, CreatedAt string
	Payload                     json.RawMessage
}

func (db *DB) QueueEntries(ctx context.Context) ([]QueueEntry, error) {
	exists, err := db.HasTable(ctx, "task_queue")
	if err != nil || !exists {
		return nil, err
	}
	columns, err := db.SQL.QueryContext(ctx, `SELECT name FROM pragma_table_info('task_queue') WHERE name='public_id'`)
	if err != nil {
		return nil, err
	}
	hasID := columns.Next()
	if err := errors.Join(columns.Err(), columns.Close()); err != nil {
		return nil, err
	}
	id := "CAST(id AS TEXT)"
	if hasID {
		id = "public_id"
	}
	rows, err := db.SQL.QueryContext(ctx, "SELECT "+id+",task_type,status,CAST(created_at AS TEXT),task_data FROM task_queue WHERE status IN ('pending','processing') ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueueEntry
	for rows.Next() {
		var e QueueEntry
		var raw string
		if err := rows.Scan(&e.ID, &e.Type, &e.Status, &e.CreatedAt, &raw); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(raw)
		if !hasID {
			var legacy struct {
				ID string `json:"task_id"`
			}
			if json.Unmarshal(e.Payload, &legacy) == nil && legacy.ID != "" {
				e.ID = legacy.ID
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type QueueTaskRecord struct {
	ID              string
	Type            string
	Status          string
	Payload         json.RawMessage
	Attempts        int
	MaxAttempts     int
	ProgressDone    int64
	ProgressTotal   int64
	CancelRequested bool
	LastError       string
	CreatedAt       string
	UpdatedAt       string
}

type QueueTaskCounts struct {
	Processing int `json:"processing"`
	Pending    int `json:"pending"`
	Failed     int `json:"failed"`
	Completed  int `json:"completed"`
	Cancelled  int `json:"cancelled"`
}

func (db *DB) RecentQueueTasks(ctx context.Context, recentLimit int) ([]QueueTaskRecord, QueueTaskCounts, error) {
	var counts QueueTaskCounts
	exists, err := db.HasTable(ctx, "task_queue")
	if err != nil || !exists {
		return nil, counts, err
	}
	columns, err := db.SQL.QueryContext(ctx, `SELECT name FROM pragma_table_info('task_queue') WHERE name='public_id'`)
	if err != nil {
		return nil, counts, err
	}
	hasPublicID := columns.Next()
	if err := errors.Join(columns.Err(), columns.Close()); err != nil {
		return nil, counts, err
	}
	if !hasPublicID {
		entries, err := db.QueueEntries(ctx)
		if err != nil {
			return nil, counts, err
		}
		out := make([]QueueTaskRecord, 0, len(entries))
		for _, e := range entries {
			if e.Status == TaskProcessing {
				counts.Processing++
			} else if e.Status == TaskPending {
				counts.Pending++
			}
			out = append(out, QueueTaskRecord{
				ID: e.ID, Type: e.Type, Status: e.Status, Payload: e.Payload,
				CreatedAt: e.CreatedAt, UpdatedAt: e.CreatedAt,
			})
		}
		return out, counts, nil
	}

	countRows, err := db.SQL.QueryContext(ctx, `SELECT status, COUNT(*) FROM task_queue GROUP BY status`)
	if err != nil {
		return nil, counts, err
	}
	for countRows.Next() {
		var status string
		var n int
		if err := countRows.Scan(&status, &n); err != nil {
			_ = countRows.Close()
			return nil, counts, err
		}
		switch status {
		case TaskProcessing:
			counts.Processing = n
		case TaskPending:
			counts.Pending = n
		case TaskFailed:
			counts.Failed = n
		case TaskCompleted:
			counts.Completed = n
		case TaskCancelled:
			counts.Cancelled = n
		}
	}
	if err := errors.Join(countRows.Err(), countRows.Close()); err != nil {
		return nil, counts, err
	}

	if recentLimit <= 0 {
		recentLimit = 50
	}
	const selectCols = `public_id, task_type, status, task_data,
		COALESCE(attempts, 0), COALESCE(max_attempts, 0),
		COALESCE(progress_done, 0), COALESCE(progress_total, 0),
		COALESCE(cancel_requested, 0), COALESCE(last_error, ''),
		CAST(created_at AS TEXT), CAST(updated_at AS TEXT)`

	scanAll := func(query string, args ...any) ([]QueueTaskRecord, error) {
		rows, err := db.SQL.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var list []QueueTaskRecord
		for rows.Next() {
			var r QueueTaskRecord
			var raw string
			var cancelInt int
			if err := rows.Scan(
				&r.ID, &r.Type, &r.Status, &raw,
				&r.Attempts, &r.MaxAttempts,
				&r.ProgressDone, &r.ProgressTotal,
				&cancelInt, &r.LastError,
				&r.CreatedAt, &r.UpdatedAt,
			); err != nil {
				return nil, err
			}
			r.Payload = json.RawMessage(raw)
			r.CancelRequested = cancelInt != 0
			list = append(list, r)
		}
		return list, rows.Err()
	}

	active, err := scanAll(
		`SELECT ` + selectCols + ` FROM task_queue
		 WHERE status IN ('processing', 'pending')
		 ORDER BY CASE status WHEN 'processing' THEN 0 ELSE 1 END, priority DESC, id ASC`,
	)
	if err != nil {
		return nil, counts, err
	}
	recent, err := scanAll(
		`SELECT `+selectCols+` FROM task_queue
		 WHERE status IN ('failed', 'completed', 'cancelled')
		 ORDER BY updated_at DESC, id DESC LIMIT ?`,
		recentLimit,
	)
	if err != nil {
		return nil, counts, err
	}
	out := make([]QueueTaskRecord, 0, len(active)+len(recent))
	out = append(out, active...)
	out = append(out, recent...)
	return out, counts, nil
}
