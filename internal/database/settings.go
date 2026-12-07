package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"biligo/internal/naming"
)

var ErrSettingUnsupported = errors.New("该配置项尚未接入 biligo")
var ErrSettingValue = errors.New("配置值格式无效")

const skipBangumiPreviewKey = "skip_bangumi_preview"

func (db *DB) SkipBangumiPreview(ctx context.Context) (bool, error) {
	item, err := db.Setting(ctx, skipBangumiPreviewKey)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := validateManagedSetting(skipBangumiPreviewKey, item.Value); err != nil {
		return false, err
	}
	return strings.TrimSpace(string(item.Value)) == "true", nil
}

func quickSubscribeSetting(key string) bool {
	switch key {
	case "favorite_quick_subscribe_path", "collection_quick_subscribe_path", "submission_quick_subscribe_path",
		"bangumi_quick_subscribe_path", "pugv_quick_subscribe_path":
		return true
	}
	return false
}

func managedSetting(key string) bool {
	return downloadSetting(key) || scanStrategySetting(key) || danmakuPolicySetting(key) || danmakuLayoutSetting(key) || key == rateLimitKey || key == rateDurationKey || key == "interval" || key == nfoTimeKey || key == nfoGenreKey || key == networkProxyKey || key == "scan_deleted_videos" || key == skipBangumiPreviewKey || key == streamFilterKey || quickSubscribeSetting(key) || naming.IsSetting(key)
}

type SettingItem struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt string          `json:"updated_at"`
}

type SettingChange struct {
	ID        int64   `json:"id"`
	Key       string  `json:"key_name"`
	Old       *string `json:"old_value"`
	New       string  `json:"new_value"`
	ChangedAt string  `json:"changed_at"`
}

type settingReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanSeconds(raw string) (time.Duration, error) {
	seconds, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || seconds > uint64((1<<63-1)/time.Second) {
		return 0, fmt.Errorf("%w: interval 必须是非负整数秒", ErrSettingValue)
	}
	return time.Duration(seconds) * time.Second, nil
}

func readScanInterval(ctx context.Context, reader settingReader, fallback time.Duration, override bool) (time.Duration, error) {
	if override {
		return fallback, nil
	}
	var raw string
	err := reader.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name='interval'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return 0, err
	}
	return scanSeconds(raw)
}

func (db *DB) ScanInterval(ctx context.Context, fallback time.Duration, override bool) (time.Duration, error) {
	if db.ReadOnly {
		return 0, nil
	}
	return readScanInterval(ctx, db.SQL, fallback, override)
}

func (db *DB) Setting(ctx context.Context, key string) (SettingItem, error) {
	if !managedSetting(key) {
		return SettingItem{}, ErrSettingUnsupported
	}
	item := SettingItem{Key: key}
	var raw string
	err := db.SQL.QueryRowContext(ctx, "SELECT value_json, CAST(updated_at AS TEXT) FROM config_items WHERE key_name=?", key).Scan(&raw, &item.UpdatedAt)
	if err != nil {
		return item, err
	}
	item.Value = json.RawMessage(raw)
	if !json.Valid(item.Value) {
		return item, ErrSettingValue
	}
	return item, nil
}

func (db *DB) SaveSettings(ctx context.Context, items map[string]json.RawMessage) (string, error) {
	if db.ReadOnly {
		return "", ErrCatalogReadOnly
	}
	filterFields := make(map[string]json.RawMessage)
	settings := make(map[string]json.RawMessage, len(items))
	for key, raw := range items {
		if key == streamFilterKey || streamFilterField(key) {
			filterFields[key] = raw
			continue
		}
		if err := validateManagedSetting(key, raw); err != nil {
			return "", err
		}
		settings[key] = raw
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var beforeNFO NFOOptions
	_, changingNFOTime := settings[nfoTimeKey]
	if changingNFOTime {
		beforeNFO, err = readNFOOptions(ctx, tx)
		if err != nil && !errors.Is(err, ErrSettingValue) {
			return "", err
		}
	}
	if len(filterFields) > 0 {
		merged, err := mergeStreamFilter(ctx, tx, filterFields)
		if err != nil {
			return "", err
		}
		if merged == nil {
			merged = json.RawMessage("null")
		}
		settings[streamFilterKey] = merged
	}
	now := time.Now().UTC().Format(time.DateTime)
	if db.LegacyCatalog {
		now = legacyTimestamp(time.Now().Unix())
	}
	for key, raw := range settings {
		var old string
		err := tx.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", key).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if old == string(raw) {
			continue
		}
		var previous any
		if err == nil {
			previous = old
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json,updated_at) VALUES(?,?,?)
			ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, key, string(raw), now); err != nil {
			return "", err
		}
		auditValue := string(raw)
		if key == networkProxyKey {
			auditValue = `"[redacted]"`
			if previous != nil {
				previous = auditValue
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO config_changes(key_name,old_value,new_value,changed_at) VALUES(?,?,?,?)", key, previous, auditValue, now); err != nil {
			return "", err
		}
		if key == "interval" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM config_items WHERE key_name=?", nextScanKey); err != nil {
				return "", err
			}
		}
	}
	if err := syncLegacyNFOOptions(ctx, tx, settings, now); err != nil {
		return "", err
	}
	for key := range settings {
		if danmakuPolicySetting(key) {
			if _, err := readDanmakuPolicy(ctx, tx); err != nil {
				return "", err
			}
			break
		}
	}
	if changingNFOTime {
		after, err := readNFOOptions(ctx, tx)
		if err != nil {
			return "", err
		}
		if after.Enabled && beforeNFO.TimeType != after.TimeType {
			if err := queueNFODates(ctx, tx, after.TimeType); err != nil {
				return "", err
			}
		}
	}
	return now, tx.Commit()
}

func (db *DB) SettingHistory(ctx context.Context, key string, limit int) ([]SettingChange, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT id,key_name,old_value,new_value,CAST(changed_at AS TEXT)
		FROM config_changes WHERE (?='' OR key_name=?)
		ORDER BY changed_at DESC,id DESC LIMIT ?`, key, key, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]SettingChange, 0)
	for rows.Next() {
		var change SettingChange
		if err := rows.Scan(&change.ID, &change.Key, &change.Old, &change.New, &change.ChangedAt); err != nil {
			return nil, err
		}
		if !managedSetting(change.Key) || change.Key == networkProxyKey {
			redacted := `"[redacted]"`
			change.New = redacted
			if change.Old != nil {
				change.Old = &redacted
			}
		}
		items = append(items, change)
	}
	return items, rows.Err()
}

// PublicSettings reads safe values used by the settings and add-source pages.
func (db *DB) PublicSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT key_name,value_json FROM config_items WHERE key_name IN (
		'scan_deleted_videos', 'favorite_quick_subscribe_path', 'collection_quick_subscribe_path',
		'submission_quick_subscribe_path', 'bangumi_quick_subscribe_path', 'pugv_quick_subscribe_path'
	)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[string]json.RawMessage)
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		if key == "scan_deleted_videos" {
			raw = strings.TrimSpace(raw)
			if raw == "true" || raw == "false" {
				values[key] = json.RawMessage(raw)
			}
			continue
		}
		var value *string
		if json.Unmarshal([]byte(raw), &value) == nil && value != nil {
			values[key] = json.RawMessage(raw)
		}
	}
	return values, rows.Err()
}
