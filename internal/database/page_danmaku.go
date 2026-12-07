package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"
)

const RefreshDanmakuTask = "refresh_danmaku"
const danmakuStatusMask = 7 << 9

type DanmakuPage struct {
	ID, PID                      int32
	CID                          int64
	CIDSnapshot                  *int64
	BVID, MediaPath              string
	PublishedAt                  time.Time
	ChapterStartMS, ChapterEndMS int64
}

func (db *DB) DanmakuPage(ctx context.Context, id int32) (DanmakuPage, error) {
	var page DanmakuPage
	var published, created string
	err := db.SQL.QueryRowContext(ctx, `SELECT p.id,p.pid,p.cid,p.danmaku_cid_snapshot,v.bvid,p.path,
        COALESCE(ch.start_ms,0),COALESCE(ch.end_ms,0),COALESCE(CAST(v.pubtime AS TEXT),''),COALESCE(CAST(v.created_at AS TEXT),'')
        FROM page p JOIN video v ON v.id=p.video_id LEFT JOIN biligo_page_chapters ch ON ch.page_id=p.id WHERE p.id=? AND p.path IS NOT NULL AND p.path<>''
		AND v.valid=1 AND v.deleted=0`, id).
		Scan(&page.ID, &page.PID, &page.CID, &page.CIDSnapshot, &page.BVID, &page.MediaPath, &page.ChapterStartMS, &page.ChapterEndMS,
			&published, &created)
	page.PublishedAt = db.danmakuTime(published)
	if page.PublishedAt.IsZero() {
		page.PublishedAt = db.danmakuTime(created)
	}
	return page, err
}

func danmakuSpec(id int32) TaskSpec {
	payload, _ := json.Marshal(DownloadPagePayload{PageID: id})
	return TaskSpec{Type: RefreshDanmakuTask, DedupeKey: strconv.FormatInt(int64(id), 10), Payload: payload}
}

func (db *DB) QueueDanmaku(ctx context.Context, id int32, allPages bool) (int, error) {
	if db.ReadOnly {
		return 0, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	column := "id"
	if allPages {
		column = "video_id"
	}
	rows, err := tx.QueryContext(ctx, `UPDATE page SET download_status=CASE WHEN EXISTS (
        SELECT 1 FROM task_queue WHERE task_type=? AND dedupe_key=CAST(page.id AS TEXT) AND status IN ('pending','processing')
		AND COALESCE(json_extract(CASE WHEN json_valid(task_data) THEN task_data ELSE '{}' END,'$.scheduled'),0)=0)
        THEN download_status ELSE download_status & ~? END
        WHERE `+column+`=? AND path IS NOT NULL AND path<>'' AND EXISTS
		(SELECT 1 FROM video v WHERE v.id=page.video_id AND v.valid=1 AND v.deleted=0) RETURNING id`, RefreshDanmakuTask, danmakuStatusMask, id)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int32
	for rows.Next() {
		var pageID int32
		if err := rows.Scan(&pageID); err != nil {
			return 0, err
		}
		ids = append(ids, pageID)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, sql.ErrNoRows
	}
	for _, pageID := range ids {
		spec := danmakuSpec(pageID)
		spec.Priority = 1
		// A scheduled worker may already be returning after the policy was disabled.
		// Retire its lease so an explicit refresh always gets a runnable task.
		if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET status='cancelled',cancel_requested=1,
			lease_token=NULL,lease_until=NULL,updated_at=CURRENT_TIMESTAMP
			WHERE task_type=? AND dedupe_key=? AND status='processing'
			AND json_extract(CASE WHEN json_valid(task_data) THEN task_data ELSE '{}' END,'$.scheduled')=1`,
			spec.Type, spec.DedupeKey); err != nil {
			return 0, err
		}
		taskID, err := enqueueTask(ctx, tx, spec)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE task_queue SET task_data=? WHERE public_id=? AND status='pending'", string(spec.Payload), taskID); err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit()
}

func (db *DB) RecordDanmaku(ctx context.Context, job Task, page DanmakuPage, currentCID int64, count int, publish func() error) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	now := time.Now()
	policy, err := readDanmakuPolicy(ctx, tx)
	if err != nil {
		return err
	}
	published := page.PublishedAt
	if published.IsZero() {
		published = now
	}
	generation := policy.stage(published, now)
	result, err := tx.ExecContext(ctx, `UPDATE page SET download_status=(download_status & ~?) | ?,
		danmaku_last_synced_at=?,danmaku_cid_snapshot=?,danmaku_last_write_count=?,
		danmaku_sync_generation=?
		WHERE id=? AND cid=? AND path=? AND EXISTS
		(SELECT 1 FROM video v WHERE v.id=page.video_id AND v.valid=1 AND v.deleted=0)`,
		danmakuStatusMask, danmakuStatusMask, db.danmakuTimestamp(now), currentCID, count, generation, page.ID, page.CID, page.MediaPath)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDownloadUnavailable
	}
	if err := publish(); err != nil {
		return err
	}
	return tx.Commit()
}
