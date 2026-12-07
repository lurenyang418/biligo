package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrVideoStatusEdit = errors.New("下载状态或分 P 选择无效")

type VideoStatusEdit struct {
	Video []DownloadStatusEdit `json:"video_updates"`
	Pages []PageStatusEdit     `json:"page_updates"`
}

type DownloadStatusEdit struct {
	Index *uint `json:"status_index"`
	Value *uint `json:"status_value"`
}

type PageStatusEdit struct {
	PageID int32                `json:"page_id"`
	Edits  []DownloadStatusEdit `json:"updates"`
}

type VideoStatusResult struct {
	Success bool        `json:"success"`
	Video   VideoInfo   `json:"video"`
	Pages   []VideoPage `json:"pages"`
}

func (db *DB) EditVideoStatus(ctx context.Context, id int32, edits VideoStatusEdit) (VideoStatusResult, error) {
	var result VideoStatusResult
	if db.ReadOnly {
		return result, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var status uint32
	if err := tx.QueryRowContext(ctx, "SELECT download_status FROM video WHERE id=?", id).Scan(&status); err != nil {
		return result, err
	}
	if len(edits.Video) > 0 || len(edits.Pages) > 0 {
		if err := checkVideoStatusWritable(ctx, tx, id); err != nil {
			return result, err
		}
	}
	if len(edits.Video) > 0 {
		next, err := applyDownloadStatusEdits(status, edits.Video)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE video SET download_status=?,valid=1 WHERE id=?", next, id); err != nil {
			return result, err
		}
		result.Success = true
	}

	seen := make(map[int32]bool)
	for _, page := range edits.Pages {
		if len(page.Edits) == 0 {
			continue
		}
		if page.PageID <= 0 || seen[page.PageID] {
			return result, ErrVideoStatusEdit
		}
		seen[page.PageID] = true
		err := tx.QueryRowContext(ctx, "SELECT download_status FROM page WHERE id=? AND video_id=?", page.PageID, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return result, ErrVideoStatusEdit
		}
		if err != nil {
			return result, err
		}
		next, err := applyDownloadStatusEdits(status, page.Edits)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE page SET download_status=? WHERE id=? AND video_id=?", next, page.PageID, id); err != nil {
			return result, err
		}
		result.Success = true
	}
	detail, err := readVideoDetail(ctx, tx, id)
	if err != nil {
		return result, err
	}
	result.Video, result.Pages = detail.Video, detail.Pages
	return result, tx.Commit()
}

func applyDownloadStatusEdits(status uint32, edits []DownloadStatusEdit) (uint32, error) {
	for _, edit := range edits {
		if edit.Index == nil || edit.Value == nil || *edit.Index >= 5 || *edit.Value > 7 {
			return 0, ErrVideoStatusEdit
		}
		shift := *edit.Index * 3
		status = (status &^ (7 << shift)) | uint32(*edit.Value)<<shift
	}
	for _, state := range decodeDownloadStatus(status) {
		if state < 4 {
			return status &^ statusComplete, nil
		}
	}
	return status | statusComplete, nil
}

func checkVideoStatusWritable(ctx context.Context, tx *sql.Tx, id int32) error {
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM page JOIN task_queue ON task_queue.dedupe_key=CAST(page.id AS TEXT)
		WHERE page.video_id=? AND task_queue.task_type IN (?,?) AND task_queue.status='processing' AND lease_until>?
	)`, id, DownloadFavoritePageTask, RefreshDanmakuTask, time.Now().UnixMilli()).Scan(&busy)
	if err == nil && busy {
		return ErrVideoDownloadActive
	}
	return err
}
