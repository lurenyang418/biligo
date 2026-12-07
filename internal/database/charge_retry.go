package database

import (
	"context"
	"errors"
)

var ErrChargeRetryUnsupported = errors.New("此视频源类型不支持重试充电视频")
var ErrChargeRetryDisabled = errors.New("请先启用此视频源及其充电视频下载选项")

func (db *DB) RetryChargeVideos(ctx context.Context, kind ScanSourceKind, id int32) (VideoBatchReset, error) {
	var result VideoBatchReset
	if !kind.Supported() || kind.EpisodeType() != 0 {
		return result, ErrChargeRetryUnsupported
	}
	if db.ReadOnly {
		return result, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var enabled, chargeAllowed bool
	err = tx.QueryRowContext(ctx, "SELECT enabled,download_charge_videos FROM "+kind.table()+" WHERE id=?", id).
		Scan(&enabled, &chargeAllowed)
	if err != nil {
		return result, err
	}
	if !enabled || !chargeAllowed {
		return result, ErrChargeRetryDisabled
	}

	policy := ""
	if db.LegacyCatalog {
		policy = " AND v.auto_download=1"
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id FROM page p JOIN video v ON v.id=p.video_id
		WHERE v.`+kind.videoKey()+`=? AND v.valid=1 AND v.deleted=0 AND v.is_charge_video=1
		AND p.path IS NULL AND p.cid>0 AND NOT EXISTS (
			SELECT 1 FROM task_queue t WHERE t.task_type=? AND t.dedupe_key=CAST(p.id AS TEXT)
			AND t.status IN ('pending','processing')
		)`+policy+" ORDER BY p.id", id, DownloadFavoritePageTask)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var ids []int32
	for rows.Next() {
		var pageID int32
		if err := rows.Scan(&pageID); err != nil {
			return result, err
		}
		ids = append(ids, pageID)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}

	videos := make(map[int32]bool)
	for _, pageID := range ids {
		page, err := readDownloadPage(ctx, tx, pageID)
		if err != nil {
			return result, err
		}
		if !page.Enabled || !page.ChargeAllowed {
			continue
		}
		if _, err := queuePageDownload(ctx, tx, pageID); err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE page SET download_status=download_status & ~? WHERE id=?", statusComplete|pageMediaStatusMask, pageID); err != nil {
			return result, err
		}
		videos[page.VideoID] = true
		result.ResettedPages++
	}
	for videoID := range videos {
		if _, err := tx.ExecContext(ctx, "UPDATE video SET download_status=download_status & ~? WHERE id=?", statusComplete|videoPageStatusMask, videoID); err != nil {
			return result, err
		}
	}
	result.ResettedVideos = len(videos)
	result.Resetted = result.ResettedPages > 0
	return result, tx.Commit()
}
