package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"time"
)

var ErrTaskPaused = errors.New("background tasks are paused")

const pauseKey = "biligo_tasks_paused"
const pauseSQL = `COALESCE((SELECT value_json='true' FROM config_items WHERE key_name='biligo_tasks_paused'),0)`
const nextScanKey = "biligo_favorites_next_scan_at"

type TaskControlState struct {
	Paused   bool `json:"is_paused"`
	Scanning bool `json:"is_scanning"`
}

type SourceScanStatus struct {
	Running    bool       `json:"is_running"`
	LastRun    *time.Time `json:"last_run"`
	LastFinish *time.Time `json:"last_finish"`
	NextRun    *time.Time `json:"next_run"`
}

func (db *DB) SourceScanStatus(ctx context.Context, fallback time.Duration, override bool) (SourceScanStatus, error) {
	var status SourceScanStatus
	if db.ReadOnly {
		return status, nil
	}
	var lastRun, lastFinish, nextRun sql.NullInt64
	err := db.SQL.QueryRowContext(ctx, `SELECT
		COALESCE(max(status='processing' AND lease_until>?),0),
		max(COALESCE(attempt_started_at,CASE WHEN attempts>0 THEN unixepoch(created_at)*1000 END)),
		max(CASE WHEN status IN ('completed','failed','cancelled') AND attempts>0 THEN unixepoch(updated_at) END),
		CASE WHEN NOT (`+pauseSQL+`) THEN (SELECT CAST(value_json AS INTEGER) FROM config_items WHERE key_name=?) END
		FROM task_queue WHERE task_type IN (?,?,?,?,?,?) AND (attempts>0 OR attempt_started_at IS NOT NULL)`,
		time.Now().UnixMilli(), nextScanKey,
		SyncFavoriteTask, SyncWatchLaterTask, SyncCollectionTask, SyncSubmissionTask, SyncBangumiTask, SyncPugvTask).
		Scan(&status.Running, &lastRun, &lastFinish, &nextRun)
	if err != nil {
		return status, err
	}
	if lastRun.Valid {
		at := time.UnixMilli(lastRun.Int64).UTC()
		status.LastRun = &at
	}
	if lastFinish.Valid {
		at := time.Unix(lastFinish.Int64, 0).UTC()
		status.LastFinish = &at
	}
	if nextRun.Valid {
		interval, err := readScanInterval(ctx, db.SQL, fallback, override)
		if err != nil {
			return status, err
		}
		if interval > 0 {
			at := time.UnixMilli(nextRun.Int64).UTC()
			status.NextRun = &at
		}
	}
	return status, nil
}

func (db *DB) TaskControlState(ctx context.Context) (TaskControlState, error) {
	var state TaskControlState
	if db.ReadOnly {
		return state, nil
	}
	err := db.SQL.QueryRowContext(ctx, `SELECT `+pauseSQL+`, EXISTS(
		SELECT 1 FROM task_queue WHERE task_type IN (?,?,?,?,?,?) AND status='processing' AND lease_until>?)`,
		SyncFavoriteTask, SyncWatchLaterTask, SyncCollectionTask, SyncSubmissionTask, SyncBangumiTask, SyncPugvTask, time.Now().UnixMilli()).Scan(&state.Paused, &state.Scanning)
	return state, err
}

func (db *DB) SetTasksPaused(ctx context.Context, paused bool) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	return setTaskPause(ctx, db.SQL, paused)
}

type catalogExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func setTaskPause(ctx context.Context, db catalogExecer, paused bool) error {
	value := "false"
	if paused {
		value = "true"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json) VALUES (?,?)
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=CURRENT_TIMESTAMP`, pauseKey, value)
	return err
}

// ScheduleSourceScans advances the shared due time and enqueues scans in one
// transaction. Multiple processes on the same database cannot schedule the same tick.
func (db *DB) ScheduleSourceScans(ctx context.Context, now time.Time, interval time.Duration, immediate bool) (int, error) {
	return db.ScheduleConfiguredSourceScans(ctx, now, interval, true, immediate)
}

func (db *DB) ScheduleConfiguredSourceScans(ctx context.Context, now time.Time, fallback time.Duration, override, immediate bool) (int, error) {
	if db.ReadOnly {
		return 0, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	interval, err := readScanInterval(ctx, tx, fallback, override)
	if err != nil {
		return 0, err
	}
	if interval == 0 && !immediate {
		return 0, nil
	}
	if immediate {
		if err := setTaskPause(ctx, tx, false); err != nil {
			return 0, err
		}
	}
	claim, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json)
		SELECT ?,? WHERE NOT (`+pauseSQL+`)
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=CURRENT_TIMESTAMP
		WHERE ? OR CAST(config_items.value_json AS INTEGER)<=?`, nextScanKey, now.Add(interval).UnixMilli(), immediate, now.UnixMilli())
	if err != nil {
		return 0, err
	}
	changed, err := claim.RowsAffected()
	if err != nil {
		return 0, err
	}
	if changed == 0 {
		return 0, tx.Commit()
	}
	count := 0
	batchID := ""
	if scanNotificationsEnabled(ctx, tx) {
		batchID = rand.Text()
	}
	strategy, err := readScanStrategy(ctx, tx)
	if err != nil {
		return 0, err
	}
	useStrategy := !immediate && (strategy.Adaptive || strategy.BatchSize > 0)
	if useStrategy {
		sources, err := db.strategySources(ctx, tx, now, interval, strategy)
		if err != nil {
			return 0, err
		}
		for _, source := range sources {
			if err := enqueueTrackedScan(ctx, tx, source.kind, source.id, batchID); err != nil {
				return 0, err
			}
		}
		count = len(sources)
	}
	for _, kind := range []ScanSourceKind{FavoriteKind, WatchLaterKind, CollectionKind, SubmissionKind, BangumiKind, PugvKind} {
		if useStrategy && kind.usesScanStrategy() {
			continue
		}
		n, err := enqueueEnabledSources(ctx, tx, kind, batchID)
		if err != nil {
			return 0, err
		}
		count += n
	}
	return count, tx.Commit()
}

func enqueueEnabledSources(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, batchID string) (int, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM "+kind.table()+" WHERE enabled=1"+kind.sourceScope()+" ORDER BY id")
	if err != nil {
		return 0, err
	}
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := enqueueTrackedScan(ctx, tx, kind, id, batchID); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (db *DB) SetSourceEnabled(ctx context.Context, kind ScanSourceKind, id int32, enabled bool) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if enabled {
		if err := checkSourceDeletionQueued(ctx, tx, kind, id); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET enabled=? WHERE id=?"+kind.sourceScope(), enabled, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	if enabled {
		if err := enqueueSingleScan(ctx, tx, kind, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
