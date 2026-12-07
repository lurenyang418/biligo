package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	nfoTimeKey          = "nfo_time_type"
	nfoGenreKey         = "nfo_include_genre"
	nfoConfigKey        = "nfo_config"
	RefreshNFODatesTask = "biligo_refresh_nfo_dates"
)

type NFOOptions struct {
	TimeType     string
	IncludeGenre bool
	Enabled      bool
}

func normalizeNFOTime(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "favtime", "fav_time":
		return "favtime"
	case "pubtime", "pub_time":
		return "pubtime"
	default:
		return ""
	}
}

func (db *DB) NFOOptions(ctx context.Context) (NFOOptions, error) {
	return readNFOOptions(ctx, db.SQL)
}

func readNFOOptions(ctx context.Context, reader settingReader) (NFOOptions, error) {
	options := NFOOptions{TimeType: "pubtime", Enabled: true}
	var nested, mode, genre []byte
	err := reader.QueryRowContext(ctx, `SELECT
		(SELECT value_json FROM config_items WHERE key_name='nfo_config'),
		(SELECT value_json FROM config_items WHERE key_name='nfo_time_type'),
		(SELECT value_json FROM config_items WHERE key_name='nfo_include_genre')`).Scan(&nested, &mode, &genre)
	if err != nil {
		return options, err
	}
	if len(mode) > 0 {
		var raw string
		if json.Unmarshal(mode, &raw) != nil || normalizeNFOTime(raw) == "" {
			return options, fmt.Errorf("%w: NFO 时间类型无效", ErrSettingValue)
		}
		options.TimeType = normalizeNFOTime(raw)
	}
	if len(genre) > 0 {
		var raw *bool
		if json.Unmarshal(genre, &raw) != nil || raw == nil {
			return options, fmt.Errorf("%w: NFO 类型标签开关无效", ErrSettingValue)
		}
		options.IncludeGenre = *raw
	}
	if len(nested) > 0 {
		var legacy struct {
			TimeType     string `json:"time_type"`
			IncludeGenre *bool  `json:"include_genre"`
			Enabled      *bool  `json:"enabled"`
		}
		if json.Unmarshal(nested, &legacy) != nil {
			return options, fmt.Errorf("%w: NFO 配置格式无效", ErrSettingValue)
		}
		if value := normalizeNFOTime(legacy.TimeType); value != "" {
			options.TimeType = value
		}
		if legacy.IncludeGenre != nil {
			options.IncludeGenre = *legacy.IncludeGenre
		}
		if legacy.Enabled != nil {
			options.Enabled = *legacy.Enabled
		}
	}
	return options, nil
}

func syncLegacyNFOOptions(ctx context.Context, tx *sql.Tx, settings map[string]json.RawMessage, at string) error {
	mode, genre := settings[nfoTimeKey], settings[nfoGenreKey]
	if mode == nil && genre == nil {
		return nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", nfoConfigKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil
	}
	if mode != nil {
		var timeType string
		_ = json.Unmarshal(mode, &timeType)
		if normalizeNFOTime(timeType) == "favtime" {
			fields["time_type"] = json.RawMessage(`"favtime"`)
		} else {
			fields["time_type"] = json.RawMessage(`"pubtime"`)
		}
	}
	if genre != nil {
		fields["include_genre"] = genre
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE config_items SET value_json=?,updated_at=? WHERE key_name=?",
		string(encoded), at, nfoConfigKey)
	return err
}

func (db *DB) LegacyVideoGenres(ctx context.Context, id int32) []string {
	if !db.LegacyCatalog {
		return nil
	}
	var hasTags bool
	if err := db.SQL.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('video') WHERE name='tags')").Scan(&hasTags); err != nil || !hasTags {
		return nil
	}
	var raw []byte
	var tags []string
	if db.SQL.QueryRowContext(ctx, "SELECT tags FROM video WHERE id=?", id).Scan(&raw) != nil || json.Unmarshal(raw, &tags) != nil {
		return nil
	}
	return tags
}

type NFODatesPayload struct {
	TimeType string `json:"nfo_time_type"`
}

func queueNFODates(ctx context.Context, tx *sql.Tx, mode string) error {
	var hasMedia bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM page WHERE path IS NOT NULL AND path<>'')").Scan(&hasMedia); err != nil || !hasMedia {
		return err
	}
	payload, _ := json.Marshal(NFODatesPayload{TimeType: mode})
	_, err := enqueueTask(ctx, tx, TaskSpec{Type: RefreshNFODatesTask, DedupeKey: rand.Text(), Payload: payload, Priority: -1})
	return err
}

type NFORecordedPage struct {
	ID               int64
	Path             string
	Pubtime, Favtime string
}

func (db *DB) NFORecordedPages(ctx context.Context, afterID int64) ([]NFORecordedPage, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT p.id,p.path,COALESCE(CAST(v.pubtime AS TEXT),''),COALESCE(CAST(v.favtime AS TEXT),'')
		FROM page p JOIN video v ON p.video_id=v.id
		WHERE p.id>? AND p.path IS NOT NULL AND p.path<>'' AND v.deleted=0
		ORDER BY p.id LIMIT 100`, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []NFORecordedPage
	for rows.Next() {
		var item NFORecordedPage
		if err := rows.Scan(&item.ID, &item.Path, &item.Pubtime, &item.Favtime); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// PublishNFODate validates the media path and setting under the same write lock
// as the final rename. A stale task never publishes after a settings change.
func (db *DB) PublishNFODate(ctx context.Context, job Task, page NFORecordedPage, mode string, publish func() error) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	options, err := readNFOOptions(ctx, tx)
	if err != nil || !options.Enabled || options.TimeType != mode {
		return err
	}
	current := NFORecordedPage{ID: page.ID}
	err = tx.QueryRowContext(ctx, `SELECT p.path,COALESCE(CAST(v.pubtime AS TEXT),''),COALESCE(CAST(v.favtime AS TEXT),'')
		FROM page p JOIN video v ON p.video_id=v.id WHERE p.id=? AND p.path IS NOT NULL AND v.deleted=0`, page.ID).
		Scan(&current.Path, &current.Pubtime, &current.Favtime)
	if errors.Is(err, sql.ErrNoRows) || err == nil && current != page {
		return nil
	}
	if err != nil {
		return err
	}
	if err := publish(); err != nil {
		return err
	}
	return tx.Commit()
}
