package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/notification"
)

const latestConfigVersion = 4

var legacySettingName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9.]{0,99}$`)

type ConfigMigrationStatus struct {
	CurrentVersion int     `json:"current_version"`
	LatestVersion  int     `json:"latest_version"`
	Pending        bool    `json:"pending"`
	LegacyDetected bool    `json:"legacy_detected"`
	LastMigratedAt *string `json:"last_migrated_at"`
}

type ConfigMigrationReport struct {
	CurrentVersion int  `json:"current_version"`
	TargetVersion  int  `json:"target_version"`
	LegacyDetected bool `json:"legacy_detected"`
	ConfigImportReport
}

type ConfigImportReport struct {
	Applied      bool     `json:"applied"`
	DryRun       bool     `json:"dry_run"`
	MappedKeys   []string `json:"mapped_keys"`
	UnmappedKeys []string `json:"unmapped_keys"`
	Notes        []string `json:"notes"`
}

func newConfigImportReport(dryRun bool) ConfigImportReport {
	return ConfigImportReport{DryRun: dryRun, MappedKeys: []string{}, UnmappedKeys: []string{}, Notes: []string{}}
}

func (db *DB) ConfigMigrationStatus(ctx context.Context) (ConfigMigrationStatus, error) {
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ConfigMigrationStatus{}, err
	}
	defer tx.Rollback()
	status, _, err := readConfigMigrationStatus(ctx, tx)
	return status, err
}

func readConfigMigrationStatus(ctx context.Context, tx *sql.Tx) (ConfigMigrationStatus, bool, error) {
	status := ConfigMigrationStatus{LatestVersion: latestConfigVersion, Pending: true}
	var hasLegacy, hasItems bool
	err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='config'),
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='config_items')`).Scan(&hasLegacy, &hasItems)
	if err != nil {
		return status, false, err
	}
	if hasLegacy {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM config)").Scan(&status.LegacyDetected); err != nil {
			return status, false, err
		}
	}
	if hasItems {
		var version, migratedAt sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT
			(SELECT value_json FROM config_items WHERE key_name='config_schema_version'),
			(SELECT value_json FROM config_items WHERE key_name='config_schema_migrated_at')`).Scan(&version, &migratedAt)
		if err != nil {
			return status, false, err
		}
		if version.Valid {
			var number *int
			if json.Unmarshal([]byte(version.String), &number) != nil || number == nil || *number < 0 {
				return status, false, fmt.Errorf("%w: 配置迁移版本无效", ErrSettingValue)
			}
			status.CurrentVersion = *number
			status.Pending = status.CurrentVersion < latestConfigVersion
		}
		if migratedAt.Valid {
			var stamp string
			if json.Unmarshal([]byte(migratedAt.String), &stamp) == nil {
				for _, layout := range []string{time.RFC3339Nano, time.DateTime} {
					if _, err := time.Parse(layout, stamp); err == nil {
						status.LastMigratedAt = &stamp
						break
					}
				}
			}
		}
	}
	return status, hasItems, nil
}

func (db *DB) MigrateConfig(ctx context.Context, dryRun bool) (ConfigMigrationReport, error) {
	report := ConfigMigrationReport{
		TargetVersion: latestConfigVersion, ConfigImportReport: newConfigImportReport(dryRun),
	}
	if db.ReadOnly && !dryRun {
		return report, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: dryRun})
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	status, hasItems, err := readConfigMigrationStatus(ctx, tx)
	if err != nil {
		return report, err
	}
	report.CurrentVersion = status.CurrentVersion
	report.LegacyDetected = status.LegacyDetected
	if !status.Pending {
		report.Notes = append(report.Notes, "当前配置已达到目标版本")
		return report, nil
	}

	var legacy map[string]json.RawMessage
	if status.LegacyDetected {
		var data sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT data FROM config LIMIT 1").Scan(&data); err != nil {
			return report, err
		}
		if !data.Valid || json.Unmarshal([]byte(data.String), &legacy) != nil || legacy == nil {
			return report, fmt.Errorf("%w: 旧版 config.data 必须是 JSON 对象", ErrSettingValue)
		}
	} else {
		report.Notes = append(report.Notes, "未检测到旧版配置数据")
	}

	at, stamp := db.configImportTime()
	if err := importLegacySettings(ctx, tx, &report.ConfigImportReport, legacy, hasItems, stamp); err != nil {
		return report, err
	}
	if dryRun {
		return report, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json,updated_at)
		VALUES ('config_schema_version',?,?), ('config_schema_migrated_at',?,?)
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`,
		latestConfigVersion, stamp, strconv.Quote(at.Format(time.RFC3339Nano)), stamp); err != nil {
		return report, err
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	report.Applied = true
	return report, nil
}

func (db *DB) configImportTime() (time.Time, string) {
	at := time.Now().UTC()
	if db.LegacyCatalog {
		return at, legacyTimestamp(at.Unix())
	}
	return at, at.Format(time.DateTime)
}

func importLegacySettings(ctx context.Context, tx *sql.Tx, report *ConfigImportReport, legacy map[string]json.RawMessage, hasItems bool, stamp string) error {
	keys := make([]string, 0, len(legacy))
	for key := range legacy {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	invalidNames := 0
	for _, key := range keys {
		if !legacySettingName.MatchString(key) {
			invalidNames++
			continue
		}
		raw, supported := legacySettingValue(key, legacy[key])
		if !supported {
			report.UnmappedKeys = append(report.UnmappedKeys, key)
			continue
		}
		if hasItems {
			var exists bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM config_items WHERE key_name=?)", key).Scan(&exists); err != nil {
				return err
			}
			if exists {
				report.Notes = append(report.Notes, "保留现有配置 "+key)
				continue
			}
		}
		report.MappedKeys = append(report.MappedKeys, key)
		if report.DryRun {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO config_items(key_name,value_json,updated_at) VALUES(?,?,?)", key, string(raw), stamp); err != nil {
			return err
		}
		auditValue := string(raw)
		if key == "auth_token" || key == "credential" || key == notificationKey || key == networkProxyKey || key == nfoConfigKey || key == concurrentLimitKey {
			auditValue = `"[redacted]"`
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO config_changes(key_name,new_value,changed_at) VALUES(?,?,?)", key, auditValue, stamp); err != nil {
			return err
		}
		if key == "interval" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM config_items WHERE key_name=?", nextScanKey); err != nil {
				return err
			}
		}
	}
	if invalidNames > 0 {
		report.Notes = append(report.Notes, fmt.Sprintf("跳过 %d 个格式无效的旧配置键", invalidNames))
	}
	return nil
}

func legacySettingValue(key string, raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	switch key {
	case concurrentLimitKey:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil || object == nil {
			return nil, false
		}
	case nfoConfigKey:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil || object == nil {
			return nil, false
		}
		if field, ok := object["time_type"]; ok && validateManagedSetting(nfoTimeKey, field) != nil {
			return nil, false
		}
		if field, ok := object["include_genre"]; ok && validateManagedSetting(nfoGenreKey, field) != nil {
			return nil, false
		}
		if field, ok := object["enabled"]; ok && validateManagedSetting(nfoGenreKey, field) != nil {
			return nil, false
		}
	case notificationKey:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil || object == nil {
			return nil, false
		}
		config, err := notification.ReadConfig(raw)
		if err != nil || config.Validate() != nil {
			return nil, false
		}
	case "auth_token":
		var token string
		if json.Unmarshal(raw, &token) != nil || strings.TrimSpace(token) != token || token == "" ||
			len(token) > 4096 || !validLegacyAuthToken(token) {
			return nil, false
		}
	case "credential":
		var credential *bilibili.Credential
		if json.Unmarshal(raw, &credential) != nil || credential == nil || credential.Normalize() != nil {
			return nil, false
		}
		encoded, err := json.Marshal(credential)
		return encoded, err == nil
	case streamFilterKey:
		filter, err := parseGlobalStreamFilter(raw)
		if err != nil {
			return nil, false
		}
		encoded, err := json.Marshal(filter)
		return encoded, err == nil
	default:
		if !managedSetting(key) || validateManagedSetting(key, raw) != nil {
			return nil, false
		}
	}
	return raw, true
}

func validLegacyAuthToken(token string) bool {
	return strings.IndexFunc(token, func(r rune) bool { return r < ' ' || r == 127 }) == -1
}
