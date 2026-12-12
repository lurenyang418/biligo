package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const DeleteSourceTask = "biligo_delete_video_source"

var ErrSourceDeletionQueued = errors.New("视频源已有待处理的删除任务")

type DeleteSourcePayload struct {
	Kind        ScanSourceKind `json:"source_type"`
	ID          int32          `json:"source_id"`
	DeleteFiles bool           `json:"delete_local_files"`
}

func (db *DB) QueueSourceDeletion(ctx context.Context, input DeleteSourcePayload) (string, error) {
	if db.ReadOnly {
		return "", ErrCatalogReadOnly
	}
	if !input.Kind.Supported() || input.ID <= 0 {
		return "", sql.ErrNoRows
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	kind, id := input.Kind, input.ID
	var exists bool
	query := "SELECT EXISTS(SELECT 1 FROM source WHERE id=? AND kind=?) OR EXISTS(SELECT 1 FROM video WHERE source_id=?)"
	if err := tx.QueryRowContext(ctx, query, id, string(kind), id).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", sql.ErrNoRows
	}
	key := sourceDeletionKey(kind, id)
	var queuedID string
	var queuedFiles bool
	err = tx.QueryRowContext(ctx, `SELECT public_id,coalesce(json_extract(task_data,'$.delete_local_files'),0) FROM task_queue
		WHERE task_type=? AND dedupe_key=? AND status IN ('pending','processing')`, DeleteSourceTask, key).
		Scan(&queuedID, &queuedFiles)
	if err == nil {
		if queuedFiles != input.DeleteFiles {
			return "", ErrSourceDeletionQueued
		}
		return queuedID, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	jobID, err := enqueueTask(ctx, tx, TaskSpec{Type: DeleteSourceTask, DedupeKey: key, Payload: payload, Priority: 1})
	if err != nil {
		return "", err
	}
	return jobID, tx.Commit()
}

func sourceDeletionKey(kind ScanSourceKind, id int32) string {
	return string(kind) + ":" + strconv.FormatInt(int64(id), 10)
}

func prepareSourceDeletion(ctx context.Context, tx *sql.Tx, job Task, input DeleteSourcePayload) error {
	if !input.Kind.Supported() || input.ID <= 0 {
		return errors.New("invalid source deletion payload")
	}
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	kind, id := input.Kind, input.ID
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page JOIN video ON video.id=page.video_id
		JOIN task_queue ON task_queue.dedupe_key=CAST(page.id AS TEXT) WHERE video.source_id=?
		AND task_queue.task_type IN (?,?) AND task_queue.status='processing' AND lease_until>?)`,
		id, DownloadFavoritePageTask, RefreshDanmakuTask, time.Now().UnixMilli()).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return ErrVideoDownloadActive
	}
	if _, err := tx.ExecContext(ctx, "UPDATE source SET enabled=0 WHERE id=? AND kind=?", id, string(kind)); err != nil {
		return err
	}
	if err := replaceSourceScan(ctx, tx, kind, id, false); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET status='cancelled',cancel_requested=1,updated_at=CURRENT_TIMESTAMP
		WHERE status='pending' AND task_type IN (?,?) AND dedupe_key IN (
			SELECT CAST(page.id AS TEXT) FROM page JOIN video ON video.id=page.video_id WHERE video.source_id=?)`,
		DownloadFavoritePageTask, RefreshDanmakuTask, id); err != nil {
		return err
	}
	if input.DeleteFiles {
		if _, err := tx.ExecContext(ctx, "UPDATE video SET deleted=1 WHERE source_id=?", id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteSource preserves a cleanup checkpoint before removing any media.
func (db *DB) DeleteSource(ctx context.Context, job Task, input DeleteSourcePayload, mediaDir string) (int, error) {
	if db.ReadOnly {
		return 0, ErrCatalogReadOnly
	}
	if input.DeleteFiles {
		if err := db.markSourceForDeletion(ctx, job, input); err != nil {
			return 0, err
		}
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := prepareSourceDeletion(ctx, tx, job, input); err != nil {
		return 0, err
	}
	kind, id := input.Kind, input.ID
	var paths []deletePageFiles
	if input.DeleteFiles {
		paths, err = orphanMediaPaths(ctx, tx, id)
		if err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM page WHERE video_id IN (SELECT video.id FROM video WHERE video.source_id=?)", id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM video WHERE source_id=?", id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM biligo_submission_seasons WHERE submission_id=?", id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM source WHERE id=? AND kind=?", id, string(kind)); err != nil {
		return 0, err
	}
	retained, err := removeVideoMedia(ctx, tx, nil, mediaDir, paths)
	if err != nil {
		return retained, err
	}
	return retained, tx.Commit()
}

func (db *DB) markSourceForDeletion(ctx context.Context, job Task, input DeleteSourcePayload) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := prepareSourceDeletion(ctx, tx, job, input); err != nil {
		return err
	}
	return tx.Commit()
}

func orphanMediaPaths(ctx context.Context, tx *sql.Tx, id int32) ([]deletePageFiles, error) {
	rows, err := tx.QueryContext(ctx, "SELECT page.path,page.image FROM page JOIN video ON page.video_id=video.id WHERE video.source_id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []deletePageFiles
	for rows.Next() {
		var file deletePageFiles
		if err := rows.Scan(&file.path, &file.image); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func checkSourceDeletionQueued(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32) error {
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_queue WHERE task_type=? AND dedupe_key=?
		AND status IN ('pending','processing'))`, DeleteSourceTask, sourceDeletionKey(kind, id)).Scan(&busy)
	if err == nil && busy {
		return ErrSourceDeletionQueued
	}
	return err
}
