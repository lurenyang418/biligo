package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type VideoDetail struct {
	Video  VideoInfo       `json:"video"`
	Pages  []VideoPage     `json:"pages"`
	Source *VideoSourceTag `json:"source"`
}

type VideoPage struct {
	ID                    int32     `json:"id"`
	PID                   int32     `json:"pid"`
	Name                  string    `json:"name"`
	DownloadStatus        [5]uint32 `json:"download_status"`
	Path                  *string   `json:"path"`
	DanmakuLastSyncedAt   *string   `json:"danmaku_last_synced_at"`
	DanmakuSyncGeneration uint32    `json:"danmaku_sync_generation"`
	DanmakuCIDSnapshot    *int64    `json:"danmaku_cid_snapshot"`
	DanmakuLastWriteCount uint32    `json:"danmaku_last_write_count"`
}

type VideoSourceTag struct {
	ID                     int32  `json:"source_id"`
	Type                   string `json:"source_type"`
	TypeLabel              string `json:"source_type_label"`
	Name                   string `json:"source_name"`
	SplitChapters          bool   `json:"split_chapters_after_download"`
	AudioOnly              bool   `json:"audio_only"`
	AudioOnlyM4AOnly       bool   `json:"audio_only_m4a_only"`
	FlatFolder             bool   `json:"flat_folder"`
	GenerateImagePostVideo bool   `json:"generate_image_post_video"`
}

func (db *DB) GetVideo(ctx context.Context, id int32) (VideoDetail, error) {
	result := VideoDetail{Pages: []VideoPage{}}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	exists, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil {
		return result, err
	}
	if !exists {
		return result, sql.ErrNoRows
	}

	result, err = readVideoDetail(ctx, tx, id)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func readVideoDetail(ctx context.Context, tx *sql.Tx, id int32) (VideoDetail, error) {
	result := VideoDetail{Pages: []VideoPage{}}
	var collection, favorite, submission, watchLater, sourceID, sourceType *int32
	var status uint32
	seasonColumn, err := videoSeasonColumn(ctx, tx)
	if err != nil {
		return result, err
	}
	v := &result.Video
	err = tx.QueryRowContext(ctx, `SELECT id, bvid, name, upper_name, path, category, download_status,
		cover, valid, is_charge_video, skip_reason, collection_id, favorite_id, submission_id,
		watch_later_id, source_id, source_type, COALESCE(CASE WHEN source_type=1 THEN `+seasonColumn+` END,''),
		COALESCE(CASE WHEN source_type=1 THEN ep_id END,'') FROM video WHERE id = ?`, id).Scan(
		&v.ID, &v.BVID, &v.Name, &v.UpperName, &v.Path, &v.Category, &status, &v.Cover, &v.Valid, &v.IsChargeVideo,
		&v.SkipReason, &collection, &favorite, &submission, &watchLater, &sourceID, &sourceType, &v.BangumiSeason, &v.BangumiEpisode)
	if err != nil {
		return result, err
	}
	v.DownloadStatus = decodeDownloadStatus(status)

	if sourceType == nil || (*sourceType != 1 && *sourceType != 2) {
		sourceID = nil
	}
	refs := []sourceTagRef{
		{sourceID, "video_source", "name", "bangumi", "番剧", "番剧"},
		{collection, "collection", "name", "collection", "合集 / 列表", "合集"},
		{favorite, "favorite", "name", "favorite", "收藏夹", "收藏夹"},
		{submission, "submission", "upper_name", "submission", "UP主投稿", "投稿"},
		{watchLater, "watch_later", "'稍后再看'", "watch_later", "稍后再看", "稍后再看"},
	}
	for _, ref := range refs {
		if ref.id != nil {
			result.Source, err = readSourceTag(ctx, tx, ref)
			if err != nil {
				return result, err
			}
			break
		}
	}

	if err := readVideoPages(ctx, tx, &result); err != nil {
		return result, err
	}
	return result, nil
}

type sourceTagRef struct {
	id                                     *int32
	table, name, kind, label, deletedLabel string
}

func readSourceTag(ctx context.Context, tx *sql.Tx, ref sourceTagRef) (*VideoSourceTag, error) {
	tag := &VideoSourceTag{
		ID: *ref.id, Type: ref.kind, TypeLabel: ref.label, GenerateImagePostVideo: true,
	}
	// Table and label expressions come from the fixed sourceTagRef list above.
	query := "SELECT " + ref.name + ", split_chapters_after_download, audio_only, audio_only_m4a_only, flat_folder FROM " + ref.table + " WHERE id = ?"
	err := tx.QueryRowContext(ctx, query, tag.ID).Scan(&tag.Name, &tag.SplitChapters, &tag.AudioOnly, &tag.AudioOnlyM4AOnly, &tag.FlatFolder)
	if errors.Is(err, sql.ErrNoRows) {
		tag.Name = fmt.Sprintf("已删除%s源 #%d", ref.deletedLabel, tag.ID)
		return tag, nil
	}
	return tag, err
}

func readVideoPages(ctx context.Context, tx *sql.Tx, result *VideoDetail) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, pid, name, download_status, path,
		danmaku_last_synced_at, danmaku_sync_generation, danmaku_cid_snapshot,
		danmaku_last_write_count, cid FROM page WHERE video_id = ? ORDER BY pid`, result.Video.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var firstCID int64
	sameCID := true
	for rows.Next() {
		var page VideoPage
		var status uint32
		var cid int64
		if err := rows.Scan(&page.ID, &page.PID, &page.Name, &status, &page.Path, &page.DanmakuLastSyncedAt,
			&page.DanmakuSyncGeneration, &page.DanmakuCIDSnapshot, &page.DanmakuLastWriteCount, &cid); err != nil {
			return err
		}
		if len(result.Pages) == 0 {
			firstCID = cid
		}
		sameCID = sameCID && cid == firstCID
		page.DownloadStatus = decodeDownloadStatus(status)
		result.Pages = append(result.Pages, page)
		if !result.Video.Valid && placeholderTitle(result.Video.Name) {
			result.Video.Name = fallbackVideoTitle(result.Video.Name, page.Name, page.Path)
		}
	}
	if result.Source != nil && len(result.Pages) > 1 && firstCID > 0 && sameCID {
		result.Source.SplitChapters = true
	}
	return rows.Err()
}
