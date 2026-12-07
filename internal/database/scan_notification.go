package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"biligo/internal/notification"
)

const scanNotificationVersion = "scan-notification-v1"
const SendScanNotificationTask = "biligo_send_scan_notification"
const scanNotificationStatsKey = "biligo_scan_notification_stats"

func scanNotificationsEnabled(ctx context.Context, tx *sql.Tx) bool {
	raw, err := readNotification(ctx, tx)
	if err != nil {
		return false
	}
	config, err := notification.ReadConfig(raw)
	return err == nil && config.ScanEnabled && config.Configured() && config.Validate() == nil
}

func enqueueSingleScan(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32) error {
	batchID := ""
	if scanNotificationsEnabled(ctx, tx) {
		batchID = "-"
	}
	return enqueueTrackedScan(ctx, tx, kind, id, batchID)
}

func enqueueTrackedScan(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32, batchID string) error {
	taskID, err := enqueueTask(ctx, tx, scanSourceSpec(kind, id))
	if err != nil || batchID == "" {
		return err
	}
	if batchID == "-" {
		batchID = taskID
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO biligo_scan_notification_members(task_id,batch_id,status)
		SELECT public_id,?,status FROM task_queue WHERE public_id=?`, batchID, taskID)
	return err
}

func recordScanDiscovery(ctx context.Context, tx *sql.Tx, taskID string, videoID int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO biligo_scan_notification_videos(task_id,video_id)
		SELECT task_id,? FROM biligo_scan_notification_members WHERE task_id=?`, videoID, taskID)
	return err
}

// QueueScanNotifications transfers finished rounds to the task queue in the
// same transaction that releases the staging data.
func (db *DB) QueueScanNotifications(ctx context.Context) error {
	if db.ReadOnly {
		return nil
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT batch_id FROM biligo_scan_notification_members GROUP BY batch_id
		HAVING sum(status IN ('pending','processing'))=0 LIMIT 25`)
	if err != nil {
		return err
	}
	var batches []string
	for rows.Next() {
		var batch string
		if err := rows.Scan(&batch); err != nil {
			_ = rows.Close()
			return err
		}
		batches = append(batches, batch)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(batches) == 0 {
		return err
	}
	raw, err := readNotification(ctx, tx)
	if err != nil {
		return err
	}
	config, configErr := notification.ReadConfig(raw)
	enabled := configErr == nil && config.ScanEnabled && config.Configured() && config.Validate() == nil
	for _, batch := range batches {
		if enabled {
			if err := queueScanSummary(ctx, tx, batch, config); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM biligo_scan_notification_members WHERE batch_id=?", batch); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func queueScanSummary(ctx context.Context, tx *sql.Tx, batch string, config notification.Config) error {
	const matching = `FROM biligo_scan_notification_members AS m
		JOIN biligo_scan_notification_videos AS n ON n.task_id=m.task_id
		JOIN video AS v ON v.id=n.video_id
		WHERE m.batch_id=? AND m.status='completed' AND v.deleted=0`
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) "+matching, batch).Scan(&count); err != nil || count < config.MinVideos {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.name,v.bvid,coalesce(CAST(v.ep_id AS TEXT),''),coalesce(v.source_type,0) `+matching+
		" ORDER BY v.id DESC LIMIT 15", batch)
	if err != nil {
		return err
	}
	var content strings.Builder
	fmt.Fprintf(&content, "本轮新增 %d 个视频。\n", count)
	shown := 0
	for rows.Next() {
		var title, bvid, episode string
		var sourceType int
		if err := rows.Scan(&title, &bvid, &episode, &sourceType); err != nil {
			_ = rows.Close()
			return err
		}
		if chars := []rune(title); len(chars) > 110 {
			title = string(chars[:110]) + "…"
		}
		fmt.Fprintf(&content, "\n- %s", title)
		if episode != "" && sourceType == PugvKind.EpisodeType() {
			fmt.Fprintf(&content, " https://www.bilibili.com/cheese/play/ep%s", episode)
		} else if episode != "" {
			fmt.Fprintf(&content, " https://www.bilibili.com/bangumi/play/ep%s", episode)
		} else if bvid != "" {
			fmt.Fprintf(&content, " https://www.bilibili.com/video/%s", bvid)
		}
		shown++
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if omitted := count - shown; omitted > 0 {
		fmt.Fprintf(&content, "\n\n另有 %d 个视频。", omitted)
	}
	payload, _ := json.Marshal(notification.Message{
		Title: "扫描完成", Content: content.String(), Event: "scan_completion",
	})
	_, err = enqueueTask(ctx, tx, TaskSpec{
		Type: SendScanNotificationTask, DedupeKey: batch, Payload: payload, MaxAttempts: config.RetryCount,
	})
	return err
}

type ScanNotificationStats struct {
	LastSent *string `json:"last_notification_time"`
	Sent     int64   `json:"total_notifications_sent"`
	Error    *string `json:"last_error"`
}

func (db *DB) ScanNotificationStats(ctx context.Context) (ScanNotificationStats, error) {
	return readScanNotificationStats(ctx, db.SQL)
}

func readScanNotificationStats(ctx context.Context, db settingReader) (ScanNotificationStats, error) {
	var stats ScanNotificationStats
	var raw []byte
	err := db.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", scanNotificationStatsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return stats, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &stats)
	}
	return stats, err
}

func (db *DB) ScanNotificationDelivered(ctx context.Context, job Task) (bool, error) {
	var sent bool
	err := db.SQL.QueryRowContext(ctx, `SELECT progress_done=1 FROM task_queue WHERE public_id=? AND lease_token=?
		AND status='processing' AND lease_until>? AND cancel_requested=0`, job.ID, job.Lease, time.Now().UnixMilli()).Scan(&sent)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrLeaseLost
	}
	return sent, err
}

// RecordScanNotification uses the leased task's progress as its delivery
// receipt so recovery after this transaction cannot send the same round twice.
func (db *DB) RecordScanNotification(ctx context.Context, job Task, deliveryError error) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	stats, err := readScanNotificationStats(ctx, tx)
	if err != nil {
		return err
	}
	if deliveryError == nil {
		result, err := tx.ExecContext(ctx, "UPDATE task_queue SET progress_done=1,progress_total=1 WHERE public_id=? AND progress_done=0", job.ID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		when := time.Now().UTC().Format(time.RFC3339Nano)
		stats.LastSent, stats.Sent, stats.Error = &when, stats.Sent+1, nil
	} else {
		msg := deliveryError.Error()
		stats.Error = &msg
	}
	raw, _ := json.Marshal(stats)
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json) VALUES (?,?)
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=CURRENT_TIMESTAMP`,
		scanNotificationStatsKey, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}
