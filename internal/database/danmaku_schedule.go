package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const scheduledDanmakuLimit = 64

// A video can belong to several sources. Any enabled source that downloads
// danmaku qualifies the page, except sources configured to keep only M4A.
const scheduledDanmakuEligible = `p.path<>'' AND p.cid>0 AND v.valid=1 AND v.deleted=0
	AND (p.download_status & (7 << 9))=(7 << 9) AND EXISTS (SELECT 1 FROM (
		SELECT enabled,download_danmaku,audio_only,audio_only_m4a_only FROM favorite WHERE id=v.favorite_id
		UNION ALL SELECT enabled,download_danmaku,audio_only,audio_only_m4a_only FROM collection WHERE id=v.collection_id
		UNION ALL SELECT enabled,download_danmaku,audio_only,audio_only_m4a_only FROM submission WHERE id=v.submission_id
		UNION ALL SELECT enabled,download_danmaku,audio_only,audio_only_m4a_only FROM watch_later WHERE id=v.watch_later_id
		UNION ALL SELECT enabled,download_danmaku,audio_only,audio_only_m4a_only FROM video_source WHERE v.source_type=1 AND type=1 AND id=v.source_id
	) s WHERE s.enabled=1 AND s.download_danmaku=1 AND NOT (s.audio_only IS 1 AND s.audio_only_m4a_only IS 1))`

type DanmakuPayload struct {
	PageID    int32 `json:"page_id"`
	Scheduled bool  `json:"scheduled,omitempty"`
}

func (db *DB) ScheduledDanmakuAllowed(ctx context.Context, id int32) (bool, error) {
	policy, err := db.DanmakuPolicy(ctx)
	if err != nil || !policy.Enabled {
		return false, err
	}
	var allowed bool
	err = db.SQL.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page p JOIN video v ON v.id=p.video_id
		WHERE p.id=? AND `+scheduledDanmakuEligible+`)`, id).Scan(&allowed)
	return allowed, err
}

type scheduledDanmakuPage struct {
	id                 int32
	published, created string
	last               sql.NullString
	generation         int
}

func (db *DB) QueueScheduledDanmaku(ctx context.Context, now time.Time) (int, error) {
	if db.ReadOnly {
		return 0, nil
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	policy, err := readDanmakuPolicy(ctx, tx)
	if err != nil || !policy.Enabled {
		return 0, err
	}
	var active int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_queue
		WHERE task_type=? AND status IN ('pending','processing')
		AND json_extract(CASE WHEN json_valid(task_data) THEN task_data ELSE '{}' END,'$.scheduled')=1`, RefreshDanmakuTask).Scan(&active)
	if err != nil {
		return 0, err
	}
	var queued, initialized int
	var after int32
	for queued+active < scheduledDanmakuLimit && initialized < 512 {
		pages, err := readScheduledDanmakuPages(ctx, tx, after, now)
		if err != nil {
			return 0, err
		}
		if len(pages) == 0 {
			break
		}
		for _, page := range pages {
			published := db.danmakuTime(page.published)
			created := db.danmakuTime(page.created)
			if published.IsZero() {
				published = created
			}
			if published.IsZero() {
				published = now
			}
			last, generation := db.danmakuTime(page.last.String), page.generation
			if last.IsZero() {
				// A completed sidecar is the baseline for a pre-upgrade download.
				// An already old page can start frozen without contacting Bilibili.
				last = created
				if last.IsZero() || last.After(now) {
					last = now
				}
				generation = policy.stage(published, now)
				if _, err := tx.ExecContext(ctx, `UPDATE page SET danmaku_last_synced_at=?,danmaku_sync_generation=?,
					danmaku_cid_snapshot=COALESCE(danmaku_cid_snapshot,cid) WHERE id=?`,
					db.danmakuTimestamp(last), generation, page.id); err != nil {
					return 0, err
				}
				initialized++
			}
			if policy.due(now, published, last, generation) {
				spec := danmakuSpec(page.id)
				spec.Payload, _ = json.Marshal(DanmakuPayload{PageID: page.id, Scheduled: true})
				spec.Priority = -1
				if _, err := enqueueTask(ctx, tx, spec); err != nil {
					return 0, err
				}
				queued++
			}
			after = page.id
			if queued+active >= scheduledDanmakuLimit || initialized >= 512 {
				break
			}
		}
	}
	return queued, tx.Commit()
}

func readScheduledDanmakuPages(ctx context.Context, tx *sql.Tx, after int32, now time.Time) ([]scheduledDanmakuPage, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.id,COALESCE(CAST(v.pubtime AS TEXT),''),COALESCE(CAST(v.created_at AS TEXT),''),
		p.danmaku_last_synced_at,p.danmaku_sync_generation FROM page p JOIN video v ON v.id=p.video_id
		WHERE p.id>? AND p.danmaku_sync_generation<4 AND NOT (`+pauseSQL+`) AND `+scheduledDanmakuEligible+`
		AND NOT EXISTS (SELECT 1 FROM task_queue t WHERE t.task_type=? AND t.dedupe_key=CAST(p.id AS TEXT)
			AND (t.status IN ('pending','processing') OR (t.status IN ('failed','cancelled') AND unixepoch(t.updated_at)>?)))
		ORDER BY p.id LIMIT 256`, after, RefreshDanmakuTask, now.Add(-time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pages []scheduledDanmakuPage
	for rows.Next() {
		var page scheduledDanmakuPage
		if err := rows.Scan(&page.id, &page.published, &page.created, &page.last, &page.generation); err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	return pages, errors.Join(rows.Err(), rows.Close())
}

func (db *DB) danmakuTime(raw string) time.Time {
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		seconds = catalogTimestamp(raw, db.LegacyCatalog)
	}
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

func (db *DB) danmakuTimestamp(at time.Time) string {
	if db.LegacyCatalog {
		return legacyTimestamp(at.Unix())
	}
	return timeField(at.Unix())
}
