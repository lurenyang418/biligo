package database

import (
	"context"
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
	Charge            *bool           `json:"download_charge_videos"`
	Cover             *bool           `json:"download_cover"`
	NFO               *bool           `json:"download_nfo"`
	Danmaku           *bool           `json:"download_danmaku"`
	Subtitle          *bool           `json:"download_subtitle"`
	AISubtitle        *bool           `json:"download_ai_subtitle"`
	SubtitleLanguage  *string         `json:"ai_subtitle_language"`
	DynamicSubmission *bool           `json:"use_dynamic_api"`
	Filter            json.RawMessage `json:"filter_option"`
}

func (db *DB) PatchSourceOptions(ctx context.Context, kindRaw string, id int32, patch SourceOptionsPatch) (VideoSource, error) {
	var source VideoSource
	if db.ReadOnly {
		return source, ErrCatalogReadOnly
	}
	kind := ScanSourceKind(kindRaw)
	if !kind.Supported() {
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

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return source, err
	}
	defer tx.Rollback()

	if kind == SubmissionKind && patch.DynamicSubmission != nil {
		if err := updateSubmissionScanMode(ctx, tx, id, *patch.DynamicSubmission); err != nil {
			return source, err
		}
	}
	_, source, err = scanVideoSourceRow(tx.QueryRowContext(ctx, `UPDATE source SET
		audio_only=COALESCE(?,audio_only),audio_only_m4a_only=COALESCE(?,audio_only_m4a_only),
		flat_folder=COALESCE(?,flat_folder),
		download_charge_videos=COALESCE(?,download_charge_videos),
		download_cover=COALESCE(?,download_cover),download_nfo=COALESCE(?,download_nfo),
		download_danmaku=COALESCE(?,download_danmaku),download_subtitle=COALESCE(?,download_subtitle),
		download_ai_subtitle=COALESCE(?,download_ai_subtitle),ai_subtitle_language=COALESCE(?,ai_subtitle_language),
		filter_option=CASE WHEN ? THEN ? ELSE filter_option END
		WHERE id=? AND kind=? RETURNING `+sourceSelectColumns,
		patch.AudioOnly, patch.M4AOnly, patch.Flat, patch.Charge, patch.Cover, patch.NFO,
		patch.Danmaku, patch.Subtitle, patch.AISubtitle, patch.SubtitleLanguage,
		len(patch.Filter) != 0, filter, id, string(kind)))
	if err != nil {
		return source, err
	}
	return source, tx.Commit()
}
