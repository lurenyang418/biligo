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
	ID                    int32         `json:"id"`
	Name                  string        `json:"name"`
	Path                  string        `json:"path"`
	Enabled               bool          `json:"enabled"`
	LatestRowAt           string        `json:"latest_row_at,omitempty"`
	ScanDeletedVideos     bool          `json:"scan_deleted_videos"`
	ScanDeletedVideosOnce bool          `json:"scan_deleted_videos_once"`
	FavoriteID            *int64        `json:"f_id"`
	CollectionID          *int64        `json:"s_id"`
	CollectionUpperID     *int64        `json:"m_id"`
	CollectionType        string        `json:"collection_type,omitempty"`
	UpperID               *int64        `json:"upper_id"`
	SeasonID              *string       `json:"season_id"`
	MediaID               *string       `json:"media_id"`
	SelectedVideos        *string       `json:"selected_videos,omitempty"`
	DownloadAllSeasons    *bool         `json:"download_all_seasons,omitempty"`
	SelectedSeasons       *[]string     `json:"selected_seasons,omitempty"`
	BlacklistKeywords     *[]string     `json:"blacklist_keywords,omitempty"`
	WhitelistKeywords     *[]string     `json:"whitelist_keywords,omitempty"`
	CaseSensitive         bool          `json:"case_sensitive"`
	MinDurationSeconds    *int32        `json:"min_duration_seconds,omitempty"`
	MaxDurationSeconds    *int32        `json:"max_duration_seconds,omitempty"`
	PublishedAfter        *string       `json:"published_after,omitempty"`
	PublishedBefore       *string       `json:"published_before,omitempty"`
	AudioOnly             bool          `json:"audio_only"`
	AudioOnlyM4AOnly      bool          `json:"audio_only_m4a_only"`
	FlatFolder            bool          `json:"flat_folder"`
	DownloadChargeVideos  bool          `json:"download_charge_videos"`
	DownloadCover         bool          `json:"download_cover"`
	DownloadNFO           bool          `json:"download_nfo"`
	DownloadDanmaku       bool          `json:"download_danmaku"`
	DownloadSubtitle      bool          `json:"download_subtitle"`
	DownloadAISubtitle    bool          `json:"download_ai_subtitle"`
	AISubtitleLanguage    string        `json:"ai_subtitle_language"`
	FilterOption          *StreamFilter `json:"filter_option,omitempty"`
	UseDynamicAPI         *bool         `json:"use_dynamic_api,omitempty"`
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

const sourceSelectColumns = `id, kind, name, path, enabled, CAST(latest_row_at AS TEXT),
	scan_deleted_videos, scan_deleted_videos_once, filter_option,
	blacklist_keywords, whitelist_keywords, keyword_case_sensitive,
	min_duration_seconds, max_duration_seconds, published_after, published_before,
	audio_only, audio_only_m4a_only, flat_folder,
	download_charge_videos, download_cover, download_nfo,
	download_danmaku, download_subtitle, download_ai_subtitle, ai_subtitle_language, meta_json`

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

	exists, err := txTableExists(ctx, tx, "source")
	if err != nil {
		return result, err
	}
	if !exists {
		if !db.ReadOnly {
			return result, tx.Commit()
		}
		return result, fmt.Errorf("%w: missing source table", ErrVideoSourceSchema)
	}

	rows, err := tx.QueryContext(ctx, "SELECT "+sourceSelectColumns+" FROM source ORDER BY id")
	if err != nil {
		return result, fmt.Errorf("read video sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		kind, s, err := scanVideoSourceRow(rows)
		if err != nil {
			return result, fmt.Errorf("read video sources: %w", err)
		}
		switch kind {
		case CollectionKind:
			result.Collection = append(result.Collection, s)
		case FavoriteKind:
			result.Favorite = append(result.Favorite, s)
		case SubmissionKind:
			result.Submission = append(result.Submission, s)
		case WatchLaterKind:
			result.WatchLater = append(result.WatchLater, s)
		case BangumiKind:
			result.Bangumi = append(result.Bangumi, s)
		case PugvKind:
			result.Pugv = append(result.Pugv, s)
		}
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("read video sources: %w", err)
	}
	return result, tx.Commit()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanVideoSourceRow(scanner rowScanner) (ScanSourceKind, VideoSource, error) {
	var kindRaw string
	var s VideoSource
	var filter, blacklist, whitelist, metaRaw []byte
	err := scanner.Scan(
		&s.ID, &kindRaw, &s.Name, &s.Path, &s.Enabled, &s.LatestRowAt,
		&s.ScanDeletedVideos, &s.ScanDeletedVideosOnce, &filter,
		&blacklist, &whitelist, &s.CaseSensitive,
		&s.MinDurationSeconds, &s.MaxDurationSeconds, &s.PublishedAfter, &s.PublishedBefore,
		&s.AudioOnly, &s.AudioOnlyM4AOnly, &s.FlatFolder,
		&s.DownloadChargeVideos, &s.DownloadCover, &s.DownloadNFO,
		&s.DownloadDanmaku, &s.DownloadSubtitle, &s.DownloadAISubtitle, &s.AISubtitleLanguage, &metaRaw,
	)
	if err != nil {
		return "", s, err
	}
	kind := ScanSourceKind(kindRaw)
	meta := decodeSourceMeta(metaRaw)
	switch kind {
	case FavoriteKind:
		s.FavoriteID = meta.FID
	case CollectionKind:
		s.CollectionID = meta.SID
		s.CollectionUpperID = meta.MID
		s.CollectionType = "season"
		if meta.CollectionType != nil && *meta.CollectionType == 1 {
			s.CollectionType = "series"
		}
	case SubmissionKind:
		s.UpperID = meta.UpperID
		s.UseDynamicAPI = meta.UseDynamicAPI
		if meta.SelectedVideos != nil {
			encoded, _ := json.Marshal(meta.SelectedVideos)
			str := string(encoded)
			s.SelectedVideos = &str
		}
	case WatchLaterKind:
		if s.Name == "" {
			s.Name = "稍后再看"
		}
	case BangumiKind, PugvKind:
		s.SeasonID = meta.SeasonID
		s.MediaID = meta.MediaID
		s.DownloadAllSeasons = meta.DownloadAllSeasons
		if len(meta.SelectedSeasons) > 0 {
			list := meta.SelectedSeasons
			s.SelectedSeasons = &list
		}
	}
	s.LatestRowAt = strings.TrimSpace(s.LatestRowAt)
	if s.LatestRowAt == "1970-01-01 00:00:00" {
		s.LatestRowAt = ""
	}
	s.FilterOption = decodeStreamFilter(filter)
	s.BlacklistKeywords = decodeSourceStrings(blacklist)
	s.WhitelistKeywords = decodeSourceStrings(whitelist)
	return kind, s, nil
}
