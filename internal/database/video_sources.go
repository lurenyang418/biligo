package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"biligo/internal/bilibili"
)

var ErrVideoSourceSchema = errors.New("video source schema is incomplete")

type VideoSources struct {
	Collection []VideoSource `json:"collection"`
	Favorite   []VideoSource `json:"favorite"`
	Submission []VideoSource `json:"submission"`
	WatchLater []VideoSource `json:"watch_later"`
	Bangumi    []VideoSource `json:"bangumi"`
	Pugv       []VideoSource `json:"pugv"`
}

type VideoSource struct {
	ID                              int32         `json:"id"`
	Name                            string        `json:"name"`
	Path                            string        `json:"path"`
	Enabled                         bool          `json:"enabled"`
	LatestRowAt                     string        `json:"latest_row_at,omitempty"`
	ScanDeletedVideos               bool          `json:"scan_deleted_videos"`
	ScanDeletedVideosOnce           bool          `json:"scan_deleted_videos_once"`
	FavoriteID                      *int64        `json:"f_id"`
	CollectionID                    *int64        `json:"s_id"`
	CollectionUpperID               *int64        `json:"m_id"`
	CollectionType                  string        `json:"collection_type,omitempty"`
	CollectionAggregateEnabled      bool          `json:"collection_aggregate_enabled"`
	CollectionAggregateSeasonNumber *int32        `json:"collection_aggregate_season_number,omitempty"`
	UpperID                         *int64        `json:"upper_id"`
	SeasonID                        *string       `json:"season_id"`
	MediaID                         *string       `json:"media_id"`
	SelectedVideos                  *string       `json:"selected_videos,omitempty"`
	DownloadAllSeasons              *bool         `json:"download_all_seasons,omitempty"`
	SelectedSeasons                 *[]string     `json:"selected_seasons,omitempty"`
	BlacklistKeywords               *[]string     `json:"blacklist_keywords,omitempty"`
	WhitelistKeywords               *[]string     `json:"whitelist_keywords,omitempty"`
	CaseSensitive                   bool          `json:"case_sensitive"`
	MinDurationSeconds              *int32        `json:"min_duration_seconds,omitempty"`
	MaxDurationSeconds              *int32        `json:"max_duration_seconds,omitempty"`
	PublishedAfter                  *string       `json:"published_after,omitempty"`
	PublishedBefore                 *string       `json:"published_before,omitempty"`
	KeywordFilters                  *[]string     `json:"keyword_filters,omitempty"`
	KeywordFilterMode               *string       `json:"keyword_filter_mode,omitempty"`
	AudioOnly                       bool          `json:"audio_only"`
	AudioOnlyM4AOnly                bool          `json:"audio_only_m4a_only"`
	FlatFolder                      bool          `json:"flat_folder"`
	SplitChaptersAfterDownload      bool          `json:"split_chapters_after_download"`
	DownloadChargeVideos            bool          `json:"download_charge_videos"`
	DownloadCover                   bool          `json:"download_cover"`
	DownloadNFO                     bool          `json:"download_nfo"`
	DownloadDanmaku                 bool          `json:"download_danmaku"`
	DownloadSubtitle                bool          `json:"download_subtitle"`
	DownloadAISubtitle              bool          `json:"download_ai_subtitle"`
	AISubtitleLanguage              string        `json:"ai_subtitle_language"`
	AIRename                        bool          `json:"ai_rename"`
	AIRenameVideoPrompt             string        `json:"ai_rename_video_prompt"`
	AIRenameAudioPrompt             string        `json:"ai_rename_audio_prompt"`
	AIRenameEnableMultiPage         bool          `json:"ai_rename_enable_multi_page"`
	AIRenameEnableCollection        bool          `json:"ai_rename_enable_collection"`
	AIRenameEnableBangumi           bool          `json:"ai_rename_enable_bangumi"`
	AIRenameRenameParentDir         bool          `json:"ai_rename_rename_parent_dir"`
	FilterOption                    *StreamFilter `json:"filter_option,omitempty"`
	UseDynamicAPI                   *bool         `json:"use_dynamic_api,omitempty"`
}

type StreamFilter = bilibili.StreamFilter

func decodeStreamFilter(raw []byte) *StreamFilter {
	var filter StreamFilter
	if json.Unmarshal(raw, &filter) != nil || !filter.Valid() {
		return nil
	}
	return &filter
}

func decodeSourceStrings(raw []byte) *[]string {
	// Pointers keep [] distinct from omitted. Decode pointer elements so JSON
	// null cannot be mistaken for an empty string.
	var values []*string
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil {
			return nil
		}
		out = append(out, *value)
	}
	return &out
}

const commonSourceColumns = `id, path, enabled, CAST(latest_row_at AS TEXT),
	scan_deleted_videos, scan_deleted_videos_once, filter_option,
	blacklist_keywords, whitelist_keywords, keyword_case_sensitive,
	min_duration_seconds, max_duration_seconds, published_after, published_before,
	keyword_filters, keyword_filter_mode, audio_only, audio_only_m4a_only, flat_folder,
	split_chapters_after_download, download_charge_videos, download_danmaku,
	download_subtitle, download_ai_subtitle, ai_subtitle_language, ai_rename,
	ai_rename_video_prompt, ai_rename_audio_prompt, ai_rename_enable_multi_page,
	ai_rename_enable_collection, ai_rename_enable_bangumi, ai_rename_rename_parent_dir`

func (db *DB) ListVideoSources(ctx context.Context) (VideoSources, error) {
	result := VideoSources{
		Collection: []VideoSource{}, Favorite: []VideoSource{}, Submission: []VideoSource{},
		WatchLater: []VideoSource{}, Bangumi: []VideoSource{}, Pugv: []VideoSource{},
	}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table'
		AND name IN ('collection', 'favorite', 'submission', 'watch_later', 'video_source')`).Scan(&count); err != nil {
		return result, err
	}
	if count == 0 && !db.ReadOnly {
		// The current biligo bootstrap creates the config schema only.
		return result, tx.Commit()
	}
	if count != 5 {
		return result, fmt.Errorf("%w: found %d of 5 source tables", ErrVideoSourceSchema, count)
	}

	queries := []struct {
		kind   sourceKind
		tail   string
		target *[]VideoSource
	}{
		{sourceCollection, `name, s_id, m_id, collection.type, aggregate_enabled, aggregate_season_number FROM collection`, &result.Collection},
		{sourceFavorite, `name, f_id FROM favorite`, &result.Favorite},
		{sourceSubmission, `upper_name, upper_id, use_dynamic_api, selected_videos FROM submission`, &result.Submission},
		{sourceWatchLater, `'稍后再看' FROM watch_later`, &result.WatchLater},
		{sourceEpisode, `name, season_id, media_id, selected_seasons, download_all_seasons FROM video_source WHERE video_source.type = 1`, &result.Bangumi},
		{sourceEpisode, `name, season_id, media_id, selected_seasons, download_all_seasons FROM video_source WHERE video_source.type = 2`, &result.Pugv},
	}
	for _, query := range queries {
		if err := readSourceRows(ctx, tx, query.kind, query.tail, query.target); err != nil {
			return result, fmt.Errorf("read video sources: %w", err)
		}
	}
	return result, tx.Commit()
}

type sourceKind uint8

const (
	sourceCollection sourceKind = iota
	sourceFavorite
	sourceSubmission
	sourceWatchLater
	sourceEpisode
)

func readSourceRows(ctx context.Context, tx *sql.Tx, kind sourceKind, selectTail string, target *[]VideoSource, args ...any) error {
	hasSidecars, err := tableColumnExists(ctx, tx, "favorite", "download_cover")
	if err != nil {
		return err
	}
	sidecarCols := "1, 1"
	if hasSidecars {
		sidecarCols = "download_cover, download_nfo"
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+commonSourceColumns+", "+sidecarCols+", "+selectTail+" ORDER BY id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s VideoSource
		var filter, blacklist, whitelist, keywords, seasons []byte
		var collectionType int32
		fields := []any{
			&s.ID, &s.Path, &s.Enabled, &s.LatestRowAt, &s.ScanDeletedVideos, &s.ScanDeletedVideosOnce, &filter,
			&blacklist, &whitelist, &s.CaseSensitive, &s.MinDurationSeconds, &s.MaxDurationSeconds, &s.PublishedAfter,
			&s.PublishedBefore, &keywords, &s.KeywordFilterMode, &s.AudioOnly, &s.AudioOnlyM4AOnly, &s.FlatFolder,
			&s.SplitChaptersAfterDownload, &s.DownloadChargeVideos, &s.DownloadDanmaku, &s.DownloadSubtitle,
			&s.DownloadAISubtitle, &s.AISubtitleLanguage, &s.AIRename, &s.AIRenameVideoPrompt, &s.AIRenameAudioPrompt,
			&s.AIRenameEnableMultiPage, &s.AIRenameEnableCollection, &s.AIRenameEnableBangumi, &s.AIRenameRenameParentDir,
			&s.DownloadCover, &s.DownloadNFO,
		}
		fields = append(fields, &s.Name)
		switch kind {
		case sourceCollection:
			fields = append(fields, &s.CollectionID, &s.CollectionUpperID, &collectionType, &s.CollectionAggregateEnabled, &s.CollectionAggregateSeasonNumber)
		case sourceFavorite:
			fields = append(fields, &s.FavoriteID)
		case sourceSubmission:
			fields = append(fields, &s.UpperID, &s.UseDynamicAPI, &s.SelectedVideos)
		case sourceEpisode:
			fields = append(fields, &s.SeasonID, &s.MediaID, &seasons, &s.DownloadAllSeasons)
		}
		if err := rows.Scan(fields...); err != nil {
			return err
		}
		if kind == sourceCollection {
			s.CollectionType = "season"
			if collectionType == 1 {
				s.CollectionType = "series"
			}
		}
		s.LatestRowAt = strings.TrimSpace(s.LatestRowAt)
		if s.LatestRowAt == "1970-01-01 00:00:00" {
			s.LatestRowAt = ""
		}
		s.FilterOption = decodeStreamFilter(filter)
		s.BlacklistKeywords = decodeSourceStrings(blacklist)
		s.WhitelistKeywords = decodeSourceStrings(whitelist)
		s.KeywordFilters = decodeSourceStrings(keywords)
		if list := decodeSourceStrings(seasons); list != nil && len(*list) > 0 {
			s.SelectedSeasons = list
		}
		*target = append(*target, s)
	}
	return rows.Err()
}
