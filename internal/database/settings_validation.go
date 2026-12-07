package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"biligo/internal/bilibili"
	"biligo/internal/naming"
	"biligo/internal/notification"
)

type SettingsValidation struct {
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

func validateManagedSetting(key string, raw []byte) error {
	if danmakuLayoutSetting(key) {
		return validateDanmakuLayoutSetting(key, raw)
	}
	if danmakuPolicySetting(key) {
		return validateDanmakuSetting(key, raw)
	}
	if scanStrategySetting(key) {
		return validateScanStrategySetting(key, raw)
	}
	if downloadSetting(key) {
		return validateDownloadSetting(key, raw)
	}
	if naming.IsSetting(key) {
		if err := naming.Validate(key, raw); err != nil {
			return fmt.Errorf("%w: %w", ErrSettingValue, err)
		}
		return nil
	}
	switch key {
	case rateLimitKey, rateDurationKey:
		return validateRateSetting(key, raw)
	case nfoTimeKey:
		var value string
		if json.Unmarshal(raw, &value) != nil || normalizeNFOTime(value) == "" {
			return fmt.Errorf("%w: NFO 时间类型无效", ErrSettingValue)
		}
	case nfoGenreKey:
		var value *bool
		if json.Unmarshal(raw, &value) != nil || value == nil {
			return fmt.Errorf("%w: NFO 类型标签开关无效", ErrSettingValue)
		}
	case networkProxyKey:
		_, err := decodeNetworkProxy(raw)
		return err
	case "interval":
		_, err := scanSeconds(string(raw))
		return err
	case "scan_deleted_videos", skipBangumiPreviewKey:
		value := strings.TrimSpace(string(raw))
		if value != "true" && value != "false" {
			return fmt.Errorf("%w: %s 必须是布尔值", ErrSettingValue, key)
		}
	case streamFilterKey:
		_, err := parseGlobalStreamFilter(raw)
		return err
	default:
		if !quickSubscribeSetting(key) {
			return fmt.Errorf("%w: %s", ErrSettingUnsupported, key)
		}
		var path *string
		if json.Unmarshal(raw, &path) != nil || path == nil || len(*path) > 4096 || strings.ContainsRune(*path, 0) {
			return fmt.Errorf("%w: %s 必须是有效的路径模板", ErrSettingValue, key)
		}
	}
	return nil
}

// ValidateSettings reads a consistent snapshot and reports only field names
// and validation messages. Stored values may include account secrets.
func (db *DB) ValidateSettings(ctx context.Context, intervalOverridden, tokenOverridden bool) (SettingsValidation, error) {
	result := SettingsValidation{Errors: []string{}, Warnings: []string{}}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT key_name,value_json FROM config_items ORDER BY key_name")
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var malformedLegacy int
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return result, err
		}
		switch {
		case managedSetting(key):
			if err := validateManagedSetting(key, raw); err != nil {
				if key == "interval" && intervalOverridden {
					result.Warnings = append(result.Warnings, "数据库中的 interval 无效，当前使用环境变量中的扫描间隔")
				} else {
					result.Errors = append(result.Errors, err.Error())
				}
			}
		case key == "auth_token":
			var token *string
			if json.Unmarshal(raw, &token) != nil {
				if tokenOverridden {
					result.Warnings = append(result.Warnings, "数据库中的 auth_token 无效，当前使用环境变量中的 Token")
				} else {
					result.Errors = append(result.Errors, "auth_token 格式无效")
				}
			}
		case key == "credential":
			var credential *bilibili.Credential
			if json.Unmarshal(raw, &credential) != nil {
				result.Errors = append(result.Errors, "B 站凭证格式无效")
			} else if credential != nil {
				if !credential.Complete() {
					result.Warnings = append(result.Warnings, "B 站登录凭证不完整")
				} else if credential.Normalize() != nil {
					result.Errors = append(result.Errors, "B 站凭证格式无效")
				}
			}
		case key == notificationKey:
			config, err := notification.ReadConfig(raw)
			if err != nil || config.Validate() != nil {
				result.Errors = append(result.Errors, "推送配置格式无效")
			}
		default:
			if !json.Valid(raw) {
				malformedLegacy++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if malformedLegacy != 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("%d 个保留配置项包含无效 JSON", malformedLegacy))
	}
	if db.ReadOnly {
		result.Warnings = append(result.Warnings, "数据库以只读方式打开，扫描和配置写入已停用")
	}
	if intervalOverridden {
		result.Warnings = append(result.Warnings, "扫描间隔由 BILIGO_FAVORITE_SCAN_INTERVAL 设置")
	}
	result.Valid = len(result.Errors) == 0
	return result, tx.Commit()
}
