package database

import (
	"context"
	"database/sql"
	"slices"
)

const BackfillVideoSizesTask = "biligo_backfill_video_sizes"

const missingVideoSize = `video.total_file_size_bytes IS NULL AND EXISTS (
	SELECT 1 FROM page WHERE page.video_id=video.id AND page.path<>''
)`

// QueueVideoSizeBackfill schedules at most one sweep of videos that have media.
func (db *DB) QueueVideoSizeBackfill(ctx context.Context) error {
	if db.ReadOnly {
		return nil
	}
	var needed bool
	if err := db.SQL.QueryRowContext(ctx, `SELECT
		NOT EXISTS (SELECT 1 FROM task_queue WHERE task_type=? AND status IN ('pending','processing'))
		AND EXISTS (SELECT 1 FROM video WHERE `+missingVideoSize+`)`, BackfillVideoSizesTask).Scan(&needed); err != nil || !needed {
		return err
	}
	_, err := db.EnqueueTask(ctx, TaskSpec{Type: BackfillVideoSizesTask, DedupeKey: "catalog", Payload: []byte("{}"), Priority: -10})
	return err
}

func (db *DB) VideosMissingSize(ctx context.Context, after int64) ([]int64, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT id FROM video WHERE id>? AND `+missingVideoSize+` ORDER BY id LIMIT 100`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (db *DB) VideoMediaPaths(ctx context.Context, id int64) ([]string, error) {
	return videoMediaPaths(ctx, db.SQL, id)
}

func videoMediaPaths(ctx context.Context, query interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, id int64) ([]string, error) {
	rows, err := query.QueryContext(ctx, "SELECT path FROM page WHERE video_id=? AND path<>'' ORDER BY id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

func (db *DB) RecordVideoSize(ctx context.Context, job Task, id int64, paths []string, size int64) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	currentPaths, err := videoMediaPaths(ctx, tx, id)
	if err != nil {
		return err
	}
	// Media can be published or cleared while the worker stats the files.
	if !slices.Equal(paths, currentPaths) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "UPDATE video SET total_file_size_bytes=? WHERE id=? AND total_file_size_bytes IS NULL", size, id); err != nil {
		return err
	}
	return tx.Commit()
}
