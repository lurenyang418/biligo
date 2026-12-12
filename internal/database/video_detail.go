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

func sourceKindLabel(kind ScanSourceKind) string {
	switch kind {
	case BangumiKind:
		return "番剧"
	case PugvKind:
		return "课程"
	case CollectionKind:
		return "合集 / 列表"
	case FavoriteKind:
		return "收藏夹"
	case SubmissionKind:
		return "UP主投稿"
	case WatchLaterKind:
		return "稍后再看"
	default:
		return string(kind)
	}
}

func readVideoDetail(ctx context.Context, tx *sql.Tx, id int32) (VideoDetail, error) {
	result := VideoDetail{Pages: []VideoPage{}}
	var sourceID *int32
	var status uint32
	v := &result.Video
	err := tx.QueryRowContext(ctx, `SELECT v.id, v.bvid, v.name, v.upper_name, v.path, v.category, v.download_status,
		v.cover, v.valid, v.is_charge_video, v.skip_reason, v.source_id,
		COALESCE(CASE WHEN s.kind='bangumi' THEN v.season_id END,''),
		COALESCE(CASE WHEN s.kind='bangumi' THEN v.ep_id END,'')
		FROM video v LEFT JOIN source s ON s.id = v.source_id WHERE v.id = ?`, id).Scan(
		&v.ID, &v.BVID, &v.Name, &v.UpperName, &v.Path, &v.Category, &status, &v.Cover, &v.Valid, &v.IsChargeVideo,
		&v.SkipReason, &sourceID, &v.BangumiSeason, &v.BangumiEpisode)
	if err != nil {
		return result, err
	}
	v.DownloadStatus = decodeDownloadStatus(status)

	if sourceID != nil {
		tag := &VideoSourceTag{ID: *sourceID, GenerateImagePostVideo: true}
		var kindRaw string
		err := tx.QueryRowContext(ctx, `SELECT kind, name, audio_only, audio_only_m4a_only, flat_folder FROM source WHERE id = ?`, *sourceID).
			Scan(&kindRaw, &tag.Name, &tag.AudioOnly, &tag.AudioOnlyM4AOnly, &tag.FlatFolder)
		if errors.Is(err, sql.ErrNoRows) {
			tag.Name = fmt.Sprintf("已删除视频源 #%d", *sourceID)
		} else if err != nil {
			return result, err
		} else {
			tag.Type = kindRaw
			tag.TypeLabel = sourceKindLabel(ScanSourceKind(kindRaw))
			if kindRaw == string(WatchLaterKind) && tag.Name == "" {
				tag.Name = "稍后再看"
			}
		}
		result.Source = tag
	}

	if err := readVideoPages(ctx, tx, &result); err != nil {
		return result, err
	}
	return result, nil
}

func readVideoPages(ctx context.Context, tx *sql.Tx, result *VideoDetail) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, pid, name, download_status, path,
		danmaku_last_synced_at, danmaku_sync_generation, danmaku_cid_snapshot,
		danmaku_last_write_count FROM page WHERE video_id = ? ORDER BY pid`, result.Video.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var page VideoPage
		var status uint32
		if err := rows.Scan(&page.ID, &page.PID, &page.Name, &status, &page.Path, &page.DanmakuLastSyncedAt,
			&page.DanmakuSyncGeneration, &page.DanmakuCIDSnapshot, &page.DanmakuLastWriteCount); err != nil {
			return err
		}
		page.DownloadStatus = decodeDownloadStatus(status)
		result.Pages = append(result.Pages, page)
		if !result.Video.Valid && placeholderTitle(result.Video.Name) {
			result.Video.Name = fallbackVideoTitle(result.Video.Name, page.Name, page.Path)
		}
	}
	return rows.Err()
}
