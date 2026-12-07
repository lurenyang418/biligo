package database

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"biligo/internal/bilibili"
)

const streamFilterKey = "filter_option"

func streamFilterField(key string) bool {
	switch key {
	case "video_max_quality", "video_min_quality", "audio_max_quality", "audio_min_quality",
		"codecs", "no_dolby_video", "no_dolby_audio", "no_hdr", "no_hires":
		return true
	}
	return false
}

func readStreamFilter(ctx context.Context, reader settingReader) (*StreamFilter, error) {
	var raw []byte
	err := reader.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", streamFilterKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseGlobalStreamFilter(raw)
}

func (db *DB) GlobalStreamFilter(ctx context.Context) (*StreamFilter, error) {
	return readStreamFilter(ctx, db.SQL)
}

func parseGlobalStreamFilter(raw []byte) (*StreamFilter, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	filter := decodeStreamFilter(raw)
	if filter == nil {
		return nil, fmt.Errorf("%w: 全局画质范围或编码不正确", ErrSettingValue)
	}
	return filter, nil
}

func mergeStreamFilter(ctx context.Context, tx *sql.Tx, fields map[string]json.RawMessage) (json.RawMessage, error) {
	if full, ok := fields[streamFilterKey]; ok {
		if len(fields) != 1 {
			return nil, fmt.Errorf("%w: 不能同时设置 filter_option 和画质字段", ErrSettingValue)
		}
		filter, err := parseGlobalStreamFilter(full)
		if err != nil || filter == nil {
			return nil, err
		}
		return json.Marshal(filter)
	}

	filter, err := readStreamFilter(ctx, tx)
	if err != nil {
		return nil, err
	}
	if filter == nil {
		defaults := bilibili.DefaultStreamFilter()
		filter = &defaults
	}
	base, err := json.Marshal(filter)
	if err != nil {
		return nil, err
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(base, &merged); err != nil {
		return nil, err
	}
	for key, value := range fields {
		merged[key] = value
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	next, err := parseGlobalStreamFilter(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(next)
}
