package database

import (
	"context"
	"database/sql"
)

type SourceDeletedModes struct {
	Persistent bool `json:"scan_deleted_videos"`
	Once       bool `json:"scan_deleted_videos_once"`
}

func (db *DB) SetSourceDeletedMode(ctx context.Context, kind ScanSourceKind, id int32, once, enabled bool) (SourceDeletedModes, error) {
	var modes SourceDeletedModes
	if db.ReadOnly {
		return modes, ErrCatalogReadOnly
	}
	if !kind.Supported() {
		return modes, sql.ErrNoRows
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return modes, err
	}
	defer tx.Rollback()
	var sourceEnabled bool
	err = tx.QueryRowContext(ctx, "SELECT scan_deleted_videos,scan_deleted_videos_once,enabled FROM source WHERE id=? AND kind=?", id, string(kind)).
		Scan(&modes.Persistent, &modes.Once, &sourceEnabled)
	if err != nil {
		return modes, err
	}
	before := modes
	if once {
		modes.Once = enabled
		if enabled {
			modes.Persistent = false
		}
	} else {
		modes.Persistent = enabled
		if enabled {
			modes.Once = false
		}
	}
	if before != modes {
		if _, err := tx.ExecContext(ctx, "UPDATE source SET scan_deleted_videos=?,scan_deleted_videos_once=? WHERE id=? AND kind=?",
			modes.Persistent, modes.Once, id, string(kind)); err != nil {
			return modes, err
		}
		if err := replaceSourceScan(ctx, tx, kind, id, sourceEnabled); err != nil {
			return modes, err
		}
	}
	return modes, tx.Commit()
}

func sourceRestoresDeleted() string {
	return "EXISTS(SELECT 1 FROM source WHERE id=? AND kind=? AND enabled=1 AND (scan_deleted_videos=1 OR scan_deleted_videos_once=1))"
}

func (db *DB) restoreListedVideo(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, sourceID int32, videoID int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE video SET deleted=0,valid=1 WHERE id=? AND deleted=1 AND "+sourceRestoresDeleted()+
		` AND NOT EXISTS(SELECT 1 FROM task_queue WHERE task_type=? AND dedupe_key=CAST(video.id AS TEXT)
			AND (status IN ('pending','processing') OR
				(status IN ('failed','cancelled') AND json_extract(CASE WHEN json_valid(task_data) THEN task_data ELSE '{}' END,'$.marked')=1
				AND EXISTS(SELECT 1 FROM page WHERE page.video_id=video.id))))`, videoID, sourceID, string(kind), DeleteVideoTask)
	return err
}
