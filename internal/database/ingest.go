package database

import (
	"context"
	"database/sql"
	"strings"
)

type IngestItem struct {
	VideoID    int32   `json:"video_id"`
	VideoName  string  `json:"video_name"`
	UpperName  string  `json:"upper_name"`
	Path       string  `json:"path"`
	IngestedAt string  `json:"ingested_at"`
	Speed      *uint64 `json:"download_speed_bps"`
	Status     string  `json:"status"`
	SeriesName *string `json:"series_name"`
}

func (db *DB) Ingests(ctx context.Context, recent bool, limit int) ([]IngestItem, error) {
	items := make([]IngestItem, 0)
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	present, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil || !present {
		return items, err
	}
	var hasShareCopy bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('video') WHERE name='share_copy')").Scan(&hasShareCopy); err != nil {
		return nil, err
	}
	shareCopy := "''"
	if hasShareCopy {
		shareCopy = "coalesce(v.share_copy,'')"
	}

	date := "coalesce(datetime(v.created_at,'+8 hours'),cast(v.created_at as text))"
	if db.LegacyCatalog || db.ReadOnly {
		date = "coalesce(datetime(v.created_at),cast(v.created_at as text))"
	}
	selectFields := "SELECT v.id,v.name,v.upper_name,v.path,v.download_status,v.deleted," + shareCopy
	query := selectFields + "," + date + " AS event_time,'',NULL FROM video v ORDER BY v.created_at DESC,v.id DESC LIMIT ?"
	args := []any{limit}
	if recent && db.ReadOnly {
		query = selectFields + "," + date + " AS event_time,'',NULL FROM video v WHERE v.download_status & 2147483648 != 0 ORDER BY v.created_at DESC,v.id DESC LIMIT ?"
	}
	if recent && !db.ReadOnly {
		query = `WITH activity AS (
			SELECT p.video_id,t.updated_at,t.status,t.task_type,t.download_average_speed,
				row_number() OVER (PARTITION BY p.video_id ORDER BY t.updated_at DESC,t.id DESC) AS rank
			FROM task_queue t JOIN page p ON p.id=CAST(t.dedupe_key AS INTEGER)
			WHERE t.task_type IN (?,?) AND t.status IN ('completed','failed')
				AND t.dedupe_key=CAST(p.id AS TEXT)
		), samples AS (
 SELECT p.video_id,t.transfer_bytes,t.transfer_nanos,
 row_number() OVER (PARTITION BY p.id ORDER BY t.updated_at DESC,t.id DESC) AS rank
 FROM task_queue t JOIN page p ON t.dedupe_key=CAST(p.id AS TEXT)
 WHERE t.task_type='download_favorite_page' AND t.status IN ('completed','failed')
 ), rates AS (
 SELECT video_id,CAST(total(transfer_bytes)*1000000000.0 / NULLIF(total(transfer_nanos),0) AS INTEGER) AS speed
 FROM samples WHERE rank=1 AND transfer_bytes>0 AND transfer_nanos>0 GROUP BY video_id
 )` + selectFields + `,
			coalesce(datetime(a.updated_at,'+8 hours'),` + date + `) AS event_time,
			coalesce(a.status,''),CASE WHEN a.task_type='download_favorite_page' THEN COALESCE(r.speed,a.download_average_speed) END
			FROM video v LEFT JOIN activity a ON a.video_id=v.id AND a.rank=1 LEFT JOIN rates r ON r.video_id=v.id
			WHERE a.video_id IS NOT NULL OR v.download_status & 2147483648 != 0
			ORDER BY event_time DESC,v.id DESC LIMIT ?`
		args = []any{DownloadFavoritePageTask, RefreshDanmakuTask, limit}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item IngestItem
		var bits uint32
		var deleted bool
		var share, taskState string
		var average sql.NullInt64
		if err := rows.Scan(&item.VideoID, &item.VideoName, &item.UpperName, &item.Path, &bits, &deleted,
			&share, &item.IngestedAt, &taskState, &average); err != nil {
			return nil, err
		}
		if average.Valid && average.Int64 > 0 {
			speed := uint64(average.Int64)
			item.Speed = &speed
		}
		item.Status = ingestStatus(bits, deleted, taskState)
		if _, rest, found := strings.Cut(share, "《"); found {
			if series, _, ok := strings.Cut(rest, "》"); ok && series != "" {
				item.SeriesName = &series
			}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func ingestStatus(bits uint32, deleted bool, taskState string) string {
	switch {
	case deleted:
		return "deleted"
	case taskState == TaskFailed:
		return "failed"
	case taskState == TaskCompleted || bits&0x7fff == 0x7fff:
		return "success"
	case bits&statusComplete != 0:
		return "failed"
	default:
		return "pending"
	}
}
