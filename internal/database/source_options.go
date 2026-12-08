package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

var ErrSourceTypeUnsupported = errors.New("不支持此视频来源类型")
var ErrInvalidSourceFilter = errors.New("无效的流筛选配置")

type SourceOptionsPatch struct {
	AudioOnly         *bool           `json:"audio_only"`
	M4AOnly           *bool           `json:"audio_only_m4a_only"`
	Flat              *bool           `json:"flat_folder"`
	SplitChapters     *bool           `json:"split_chapters_after_download"`
	Charge            *bool           `json:"download_charge_videos"`
	Cover             *bool           `json:"download_cover"`
	NFO               *bool           `json:"download_nfo"`
	Danmaku           *bool           `json:"download_danmaku"`
	Subtitle          *bool           `json:"download_subtitle"`
	AISubtitle        *bool           `json:"download_ai_subtitle"`
	SubtitleLanguage  *string         `json:"ai_subtitle_language"`
	Rename            *bool           `json:"ai_rename"`
	VideoPrompt       *string         `json:"ai_rename_video_prompt"`
	AudioPrompt       *string         `json:"ai_rename_audio_prompt"`
	RenameMultiPage   *bool           `json:"ai_rename_enable_multi_page"`
	RenameCollection  *bool           `json:"ai_rename_enable_collection"`
	RenameBangumi     *bool           `json:"ai_rename_enable_bangumi"`
	RenameParent      *bool           `json:"ai_rename_rename_parent_dir"`
	DynamicSubmission *bool           `json:"use_dynamic_api"`
	Aggregate         *bool           `json:"collection_aggregate_enabled"`
	Filter            json.RawMessage `json:"filter_option"`
}

func (db *DB) PatchSourceOptions(ctx context.Context, kind string, id int32, patch SourceOptionsPatch) (VideoSource, error) {
	var source VideoSource
	if db.ReadOnly {
		return source, ErrCatalogReadOnly
	}
	var table, readColumns string
	var readKind sourceKind
	where, whereArgs := "id=?", []any{id}
	switch kind {
	case "favorite":
		table, readColumns, readKind = "favorite", "name,f_id", sourceFavorite
	case "collection":
		table, readColumns, readKind = "collection", "name,s_id,m_id,type,aggregate_enabled,aggregate_season_number", sourceCollection
	case "submission":
		table, readColumns, readKind = "submission", "upper_name,upper_id,use_dynamic_api,selected_videos", sourceSubmission
	case "watch_later":
		table, readColumns, readKind = "watch_later", "'稍后再看'", sourceWatchLater
	case "bangumi", "pugv":
		table, readColumns, readKind = "video_source", "name,season_id,media_id,selected_seasons,download_all_seasons", sourceEpisode
		sourceType := 1
		if kind == "pugv" {
			sourceType = 2
		}
		where += " AND type=?"
		whereArgs = append(whereArgs, sourceType)
	default:
		return source, ErrSourceTypeUnsupported
	}
	if patch.SubtitleLanguage != nil {
		language := strings.TrimSpace(*patch.SubtitleLanguage)
		if language == "" {
			language = "zh-CN"
		}
		patch.SubtitleLanguage = &language
	}
	var filter any
	if len(patch.Filter) != 0 && string(patch.Filter) != "null" {
		parsed := decodeStreamFilter(patch.Filter)
		if parsed == nil || len(parsed.Codecs) == 0 {
			return source, ErrInvalidSourceFilter
		}
		encoded, err := json.Marshal(parsed)
		if err != nil {
			return source, err
		}
		filter = string(encoded)
	}
	query := `UPDATE ` + table + ` SET
		audio_only=COALESCE(?,audio_only),audio_only_m4a_only=COALESCE(?,audio_only_m4a_only),
		flat_folder=COALESCE(?,flat_folder),split_chapters_after_download=COALESCE(?,split_chapters_after_download),
		download_charge_videos=COALESCE(?,download_charge_videos),
		download_cover=COALESCE(?,download_cover),download_nfo=COALESCE(?,download_nfo),
		download_danmaku=COALESCE(?,download_danmaku),download_subtitle=COALESCE(?,download_subtitle),
		download_ai_subtitle=COALESCE(?,download_ai_subtitle),ai_subtitle_language=COALESCE(?,ai_subtitle_language),
		ai_rename=COALESCE(?,ai_rename),ai_rename_video_prompt=COALESCE(?,ai_rename_video_prompt),
		ai_rename_audio_prompt=COALESCE(?,ai_rename_audio_prompt),ai_rename_enable_multi_page=COALESCE(?,ai_rename_enable_multi_page),
		ai_rename_enable_collection=COALESCE(?,ai_rename_enable_collection),ai_rename_enable_bangumi=COALESCE(?,ai_rename_enable_bangumi),
		ai_rename_rename_parent_dir=COALESCE(?,ai_rename_rename_parent_dir),
		filter_option=CASE WHEN ? THEN ? ELSE filter_option END`
	args := []any{patch.AudioOnly, patch.M4AOnly, patch.Flat, patch.SplitChapters, patch.Charge, patch.Cover, patch.NFO, patch.Danmaku, patch.Subtitle,
		patch.AISubtitle, patch.SubtitleLanguage, patch.Rename, patch.VideoPrompt, patch.AudioPrompt, patch.RenameMultiPage,
		patch.RenameCollection, patch.RenameBangumi, patch.RenameParent, len(patch.Filter) != 0, filter}
	args = append(args, whereArgs...)

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return source, err
	}
	defer tx.Rollback()
	if readKind == sourceSubmission && patch.DynamicSubmission != nil {
		if err := updateSubmissionScanMode(ctx, tx, id, *patch.DynamicSubmission); err != nil {
			return source, err
		}
	}
	if readKind == sourceCollection && patch.Aggregate != nil {
		var enabled bool
		err := tx.QueryRowContext(ctx, `UPDATE collection SET aggregate_enabled=? WHERE id=? AND aggregate_enabled<>?
			RETURNING enabled`, *patch.Aggregate, id, *patch.Aggregate).Scan(&enabled)
		switch {
		case err == nil:
			if err := replaceSourceScan(ctx, tx, CollectionKind, id, enabled); err != nil {
				return source, err
			}
		case !errors.Is(err, sql.ErrNoRows):
			return source, err
		}
	}
	if err := tx.QueryRowContext(ctx, query+" WHERE "+where+" RETURNING id", args...).Scan(&source.ID); err != nil {
		return source, err
	}
	var result []VideoSource
	tail := readColumns + " FROM " + table + " WHERE " + where
	if err := readSourceRows(ctx, tx, readKind, tail, &result, whereArgs...); err != nil {
		return source, err
	}
	if len(result) != 1 {
		return source, sql.ErrNoRows
	}
	return result[0], tx.Commit()
}
