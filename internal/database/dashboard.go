package database

import (
	"context"
	"database/sql"
	"time"
)

type Dashboard struct {
	EnabledFavorites   int64            `json:"enabled_favorites"`
	EnabledCollections int64            `json:"enabled_collections"`
	EnabledSubmissions int64            `json:"enabled_submissions"`
	EnabledBangumi     int64            `json:"enabled_bangumi"`
	EnabledPugv        int64            `json:"enabled_pugv"`
	EnableWatchLater   bool             `json:"enable_watch_later"`
	TotalFavorites     int64            `json:"total_favorites"`
	TotalCollections   int64            `json:"total_collections"`
	TotalSubmissions   int64            `json:"total_submissions"`
	TotalBangumi       int64            `json:"total_bangumi"`
	TotalPugv          int64            `json:"total_pugv"`
	TotalWatchLater    int64            `json:"total_watch_later"`
	VideosByDay        []DayCount       `json:"videos_by_day"`
	MonitoringStatus   MonitoringStatus `json:"monitoring_status"`
}

type DayCount struct {
	Day   string `json:"day"`
	Count int64  `json:"cnt"`
}

type MonitoringStatus struct {
	TotalSources    int64   `json:"total_sources"`
	ActiveSources   int64   `json:"active_sources"`
	InactiveSources int64   `json:"inactive_sources"`
	LastScanTime    *string `json:"last_scan_time"`
	NextScanTime    *string `json:"next_scan_time"`
	IsScanning      bool    `json:"is_scanning"`
}

func (db *DB) Dashboard(ctx context.Context, now time.Time, scheduled bool) (Dashboard, error) {
	var result Dashboard
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	var enabledWatchLater int64
	for _, source := range []struct {
		kind           ScanSourceKind
		enabled, total *int64
	}{
		{FavoriteKind, &result.EnabledFavorites, &result.TotalFavorites},
		{CollectionKind, &result.EnabledCollections, &result.TotalCollections},
		{SubmissionKind, &result.EnabledSubmissions, &result.TotalSubmissions},
		{BangumiKind, &result.EnabledBangumi, &result.TotalBangumi},
		{PugvKind, &result.EnabledPugv, &result.TotalPugv},
		{WatchLaterKind, &enabledWatchLater, &result.TotalWatchLater},
	} {
		query := "SELECT COUNT(*), COUNT(CASE WHEN enabled=1 THEN 1 END) FROM " + source.kind.table() + " WHERE 1=1" + source.kind.sourceScope()
		if err := tx.QueryRowContext(ctx, query).Scan(source.total, source.enabled); err != nil {
			return result, err
		}
	}

	result.EnableWatchLater = enabledWatchLater > 0
	status := &result.MonitoringStatus
	status.TotalSources = result.TotalFavorites + result.TotalCollections + result.TotalSubmissions + result.TotalBangumi + result.TotalPugv + min(1, result.TotalWatchLater)
	status.ActiveSources = result.EnabledFavorites + result.EnabledCollections + result.EnabledSubmissions + result.EnabledBangumi + result.EnabledPugv + min(1, enabledWatchLater)
	status.InactiveSources = status.TotalSources - status.ActiveSources

	catalogNow := now.UTC()
	if db.LegacyCatalog || db.ReadOnly {
		catalogNow = catalogNow.In(time.FixedZone("UTC+8", 8*60*60))
	}
	first := catalogNow.AddDate(0, 0, -6).Format(time.DateOnly)
	end := catalogNow.AddDate(0, 0, 1).Format(time.DateOnly)
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE days(day) AS (
		SELECT ? UNION ALL SELECT date(day,'+1 day') FROM days WHERE date(day,'+1 day') < ?
	), counts AS (
		SELECT substr(created_at,1,10) AS day, count(*) AS cnt FROM video
		WHERE created_at >= ? AND created_at < ? GROUP BY substr(created_at,1,10)
	)
	SELECT days.day, coalesce(counts.cnt,0) FROM days LEFT JOIN counts USING(day) ORDER BY days.day`, first, end, first, end)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var day DayCount
		if err := rows.Scan(&day.Day, &day.Count); err != nil {
			return result, err
		}
		result.VideosByDay = append(result.VideosByDay, day)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}

	if !db.ReadOnly {
		var last sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT
			MAX(CASE WHEN status='completed' THEN strftime('%Y-%m-%dT%H:%M:%SZ',updated_at) END),
			COALESCE(MAX(status='processing' AND lease_until>?),0)
			FROM task_queue WHERE task_type IN (?,?,?,?,?,?) AND public_id NOT LIKE 'hei-%'`,
			now.UnixMilli(), SyncFavoriteTask, SyncWatchLaterTask, SyncCollectionTask, SyncSubmissionTask, SyncBangumiTask, SyncPugvTask).
			Scan(&last, &status.IsScanning)
		if err != nil {
			return result, err
		}
		if last.Valid {
			status.LastScanTime = &last.String
		}
		if scheduled {
			var next sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT (SELECT CAST(value_json AS INTEGER) FROM config_items WHERE key_name=? AND NOT (`+pauseSQL+`))`, nextScanKey).Scan(&next)
			if err != nil {
				return result, err
			}
			if next.Valid && next.Int64 > 0 {
				formatted := time.UnixMilli(next.Int64).UTC().Format(time.RFC3339)
				status.NextScanTime = &formatted
			}
		}
	}
	return result, tx.Commit()
}
