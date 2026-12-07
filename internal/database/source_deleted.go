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
	where := " WHERE id=?" + kind.sourceScope()
	err = tx.QueryRowContext(ctx, "SELECT scan_deleted_videos,scan_deleted_videos_once,enabled FROM "+kind.table()+where, id).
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
		if _, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET scan_deleted_videos=?,scan_deleted_videos_once=?"+where,
			modes.Persistent, modes.Once, id); err != nil {
			return modes, err
		}
		// A scan started under the previous mode cannot consume a newly set
		// one-shot option or write restored records after it is disabled.
		if err := replaceSourceScan(ctx, tx, kind, id, sourceEnabled); err != nil {
			return modes, err
		}
	}
	return modes, tx.Commit()
}

func sourceRestoresDeleted(kind ScanSourceKind) string {
	return "EXISTS(SELECT 1 FROM " + kind.table() + " WHERE id=?" + kind.sourceScope() +
		" AND enabled=1 AND (scan_deleted_videos=1 OR scan_deleted_videos_once=1))"
}

func (db *DB) restoreListedVideo(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, sourceID int32, videoID int64) error {
	set := "deleted=0,valid=1"
	if db.LegacyCatalog {
		set += ",auto_download=1"
	}
	// The caller has matched this result to the source and verified its lease.
	// Keep downloaded page IDs, files and their CID snapshots intact.
	_, err := tx.ExecContext(ctx, "UPDATE video SET "+set+" WHERE id=? AND deleted=1 AND "+sourceRestoresDeleted(kind)+
		` AND NOT EXISTS(SELECT 1 FROM task_queue WHERE task_type=? AND dedupe_key=CAST(video.id AS TEXT)
			AND (status IN ('pending','processing') OR
				(status IN ('failed','cancelled') AND json_extract(CASE WHEN json_valid(task_data) THEN task_data ELSE '{}' END,'$.marked')=1
				AND EXISTS(SELECT 1 FROM page WHERE page.video_id=video.id))))`, videoID, sourceID, DeleteVideoTask)
	return err
}
