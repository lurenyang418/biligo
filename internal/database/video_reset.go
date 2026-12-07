package database

import (
	"context"
	"database/sql"
	"errors"
)

var ErrVideoDownloadActive = errors.New("视频有正在执行的分 P 下载或弹幕任务，请稍后重置")

const (
	statusComplete      uint32 = 1 << 31
	videoPageStatusMask uint32 = 7 << 12
)

type VideoReset struct {
	Resetted bool        `json:"resetted"`
	Video    VideoInfo   `json:"video"`
	Pages    []VideoPage `json:"pages"`
}

type VideoBatchReset struct {
	Resetted       bool `json:"resetted"`
	ResettedVideos int  `json:"resetted_videos_count"`
	ResettedPages  int  `json:"resetted_pages_count"`
}

type SpecificTaskReset struct {
	VideoListQuery
	Common []*uint `json:"task_indexes"`
	Video  []*uint `json:"video_task_indexes"`
	Page   []*uint `json:"page_task_indexes"`
}

type resetSelection struct {
	all, force  bool
	video, page uint32
}

func (db *DB) ResetSpecificTasks(ctx context.Context, request SpecificTaskReset) (VideoBatchReset, error) {
	videoIndexes, pageIndexes := request.Video, request.Page
	if len(videoIndexes) == 0 {
		videoIndexes = request.Common
	}
	if len(pageIndexes) == 0 {
		pageIndexes = request.Common
	}
	video, err := taskIndexMask(videoIndexes)
	if err != nil {
		return VideoBatchReset{}, err
	}
	page, err := taskIndexMask(pageIndexes)
	if err != nil || video|page == 0 {
		return VideoBatchReset{}, ErrVideoStatusEdit
	}
	return db.resetVideoBatch(ctx, request.VideoListQuery, resetSelection{force: request.Force, video: video, page: page})
}

func taskIndexMask(indices []*uint) (uint32, error) {
	var mask uint32
	for _, index := range indices {
		if index == nil || *index >= 5 {
			return 0, ErrVideoStatusEdit
		}
		mask |= 1 << *index
	}
	return mask, nil
}

func (db *DB) ResetVideo(ctx context.Context, id int32, force bool) (VideoReset, error) {
	var result VideoReset
	if db.ReadOnly {
		return result, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	counts, err := resetVideoRows(ctx, tx, " WHERE video.id=?", []any{id}, resetSelection{all: true, force: force})
	if err != nil {
		return result, err
	}
	detail, err := readVideoDetail(ctx, tx, id)
	if err != nil {
		return result, err
	}
	return VideoReset{Resetted: counts.Resetted, Video: detail.Video, Pages: detail.Pages}, tx.Commit()
}

func (db *DB) ResetVideos(ctx context.Context, query VideoListQuery) (VideoBatchReset, error) {
	return db.resetVideoBatch(ctx, query, resetSelection{all: true, force: query.Force})
}

func (db *DB) resetVideoBatch(ctx context.Context, query VideoListQuery, selection resetSelection) (VideoBatchReset, error) {
	var result VideoBatchReset
	if db.ReadOnly {
		return result, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	showDeleted, err := readShowDeleted(ctx, tx)
	if err != nil {
		return result, err
	}
	where, args := query.where(showDeleted)
	result, err = resetVideoRows(ctx, tx, where, args, selection)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

type pageReset struct {
	id     int32
	status uint32
}

type videoResetRow struct {
	id      int32
	status  uint32
	changed bool
	pages   []pageReset
}

func resetVideoRows(ctx context.Context, tx *sql.Tx, where string, args []any, selection resetSelection) (VideoBatchReset, error) {
	var result VideoBatchReset
	rows, err := tx.QueryContext(ctx, `SELECT video.id,video.download_status,page.id,page.download_status
		FROM video LEFT JOIN page ON page.video_id=video.id`+where+" ORDER BY video.id", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var changed []videoResetRow
	var current *videoResetRow
	appendChanged := func() {
		if current != nil && (current.changed || len(current.pages) > 0) {
			changed = append(changed, *current)
		}
	}
	for rows.Next() {
		var videoID int32
		var status uint32
		var pageID, pageStatus sql.NullInt64
		if err := rows.Scan(&videoID, &status, &pageID, &pageStatus); err != nil {
			return result, err
		}
		if current == nil || current.id != videoID {
			appendChanged()
			next := selection.reset(status, selection.video)
			current = &videoResetRow{id: videoID, status: next, changed: next != status}
		}
		if pageID.Valid {
			previous := uint32(pageStatus.Int64)
			if next := selection.reset(previous, selection.page); next != previous {
				current.pages = append(current.pages, pageReset{int32(pageID.Int64), next})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	appendChanged()
	for _, video := range changed {
		if err := checkVideoStatusWritable(ctx, tx, video.id); err != nil {
			return result, err
		}
		for _, page := range video.pages {
			if _, err := tx.ExecContext(ctx, "UPDATE page SET download_status=? WHERE id=?", page.status, page.id); err != nil {
				return result, err
			}
		}
		if len(video.pages) != 0 {
			video.status &^= videoPageStatusMask | statusComplete
		}
		if _, err := tx.ExecContext(ctx, "UPDATE video SET download_status=?,valid=1 WHERE id=?", video.status, video.id); err != nil {
			return result, err
		}
		result.ResettedVideos++
		result.ResettedPages += len(video.pages)
	}
	result.Resetted = result.ResettedVideos > 0
	return result, nil
}

// Each status occupies three bits. The high bit tracks whether any subtask
// can still run. Preserve the other bits when changing one of the subtasks.
func resetDownloadStatus(status uint32, force bool) uint32 {
	if force {
		if status&0x7fff != 0 {
			return status &^ (0x7fff | statusComplete)
		}
		return status
	}
	for idx, state := range decodeDownloadStatus(status) {
		if state >= 4 && state < 7 {
			status &^= 7 << (3 * idx)
			state = 0
		}
		if state < 4 {
			status &^= statusComplete
		}
	}
	return status
}

// Selective retry clears partial failure counts too, while regular reset only
// clears failed states that have reached the retry limit.
func (s resetSelection) reset(status, mask uint32) uint32 {
	if s.all {
		return resetDownloadStatus(status, s.force)
	}
	previous := status
	for index, state := range decodeDownloadStatus(status) {
		if mask&(1<<index) != 0 && state != 0 && (s.force || state != 7) {
			status &^= 7 << (3 * index)
		}
	}
	if status != previous {
		status &^= statusComplete
	}
	return status
}
