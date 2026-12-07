package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const danmakuPolicyKey = "danmaku_update_policy"
const danmakuPolicyPrefix = "danmaku_update_"

type DanmakuPolicy struct {
	Enabled        bool `json:"enabled"`
	FreshDays      int  `json:"fresh_days"`
	FreshHours     int  `json:"fresh_interval_hours"`
	MatureDays     int  `json:"mature_days"`
	MatureInterval int  `json:"mature_interval_days"`
	ColdDays       int  `json:"cold_days"`
	ColdInterval   int  `json:"cold_interval_days"`
}

func defaultDanmakuPolicy() DanmakuPolicy {
	return DanmakuPolicy{FreshDays: 3, FreshHours: 6, MatureDays: 30, MatureInterval: 3, ColdDays: 180, ColdInterval: 30}
}

func danmakuPolicySetting(key string) bool {
	switch key {
	case danmakuPolicyKey, "danmaku_update_enabled", "danmaku_update_fresh_days", "danmaku_update_fresh_interval_hours",
		"danmaku_update_mature_days", "danmaku_update_mature_interval_days", "danmaku_update_cold_days", "danmaku_update_cold_interval_days":
		return true
	}
	return false
}

func validateDanmakuSetting(key string, raw []byte) error {
	switch key {
	case danmakuPolicyKey:
		policy := defaultDanmakuPolicy()
		if strings.TrimSpace(string(raw)) != "null" && json.Unmarshal(raw, &policy) == nil {
			return policy.validate()
		}
	case "danmaku_update_enabled":
		var flag *bool
		if json.Unmarshal(raw, &flag) == nil && flag != nil {
			return nil
		}
	default:
		var number *int
		if json.Unmarshal(raw, &number) == nil && number != nil && *number >= 0 && *number <= 100000 &&
			(*number > 0 || strings.HasSuffix(key, "_days") && !strings.Contains(key, "_interval_")) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrSettingValue, key)
}

func (p DanmakuPolicy) validate() error {
	if p.FreshDays < 0 || p.FreshDays > p.MatureDays || p.MatureDays > p.ColdDays || p.ColdDays > 100000 ||
		p.FreshHours <= 0 || p.FreshHours > 100000 || p.MatureInterval <= 0 || p.MatureInterval > 100000 ||
		p.ColdInterval <= 0 || p.ColdInterval > 100000 {
		return fmt.Errorf("%w: 弹幕更新阶段或间隔无效", ErrSettingValue)
	}
	return nil
}

func (p DanmakuPolicy) Settings() map[string]any {
	return map[string]any{
		"danmaku_update_enabled": p.Enabled, "danmaku_update_fresh_days": p.FreshDays,
		"danmaku_update_fresh_interval_hours": p.FreshHours, "danmaku_update_mature_days": p.MatureDays,
		"danmaku_update_mature_interval_days": p.MatureInterval, "danmaku_update_cold_days": p.ColdDays,
		"danmaku_update_cold_interval_days": p.ColdInterval,
	}
}

func (db *DB) DanmakuPolicy(ctx context.Context) (DanmakuPolicy, error) {
	return readDanmakuPolicy(ctx, db.SQL)
}

func readDanmakuPolicy(ctx context.Context, reader settingReader) (DanmakuPolicy, error) {
	policy := defaultDanmakuPolicy()
	var raw string
	err := reader.QueryRowContext(ctx, `SELECT json_group_object(key_name,value_json)
		FROM config_items WHERE key_name GLOB 'danmaku_update_*'`).Scan(&raw)
	if err != nil {
		return policy, err
	}
	var settings map[string]string
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return policy, err
	}
	if legacy, exists := settings[danmakuPolicyKey]; exists {
		if err := validateDanmakuSetting(danmakuPolicyKey, []byte(legacy)); err != nil {
			return policy, err
		}
		if err := json.Unmarshal([]byte(legacy), &policy); err != nil {
			return policy, err
		}
	}
	overrides := make(map[string]json.RawMessage)
	for key, value := range settings {
		if key != danmakuPolicyKey && danmakuPolicySetting(key) {
			if err := validateDanmakuSetting(key, []byte(value)); err != nil {
				return policy, err
			}
			overrides[strings.TrimPrefix(key, danmakuPolicyPrefix)] = json.RawMessage(value)
		}
	}
	encoded, err := json.Marshal(overrides)
	if err != nil {
		return policy, err
	}
	if err := json.Unmarshal(encoded, &policy); err != nil {
		return policy, err
	}
	return policy, policy.validate()
}

const (
	danmakuFresh = 1 + iota
	danmakuMature
	danmakuCold
	danmakuFrozen
)

func (p DanmakuPolicy) stage(published, now time.Time) int {
	days := int(max(0, now.Sub(published)) / (24 * time.Hour))
	switch {
	case days < p.FreshDays:
		return danmakuFresh
	case days < p.MatureDays:
		return danmakuMature
	case days < p.ColdDays:
		return danmakuCold
	default:
		return danmakuFrozen
	}
}

func (p DanmakuPolicy) due(now, published, last time.Time, generation int) bool {
	if generation >= danmakuFrozen {
		return false
	}
	target := p.stage(published, now)
	if last.IsZero() || target < danmakuFrozen && target > generation {
		return true
	}
	switch target {
	case danmakuFresh:
		return now.Sub(last) >= time.Duration(p.FreshHours)*time.Hour
	case danmakuMature:
		return now.Sub(last) >= time.Duration(p.MatureInterval)*24*time.Hour
	default:
		return now.Sub(last) >= time.Duration(p.ColdInterval)*24*time.Hour
	}
}
