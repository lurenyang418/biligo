package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const danmakuLayoutKey = "danmaku_option"
const danmakuLayoutPrefix = "danmaku_"

type DanmakuLayout struct {
	Duration         float64 `json:"duration"`
	Font             string  `json:"font"`
	FontSize         int     `json:"font_size"`
	WidthRatio       float64 `json:"width_ratio"`
	HorizontalGap    float64 `json:"horizontal_gap"`
	LaneSize         int     `json:"lane_size"`
	FloatPercentage  float64 `json:"float_percentage"`
	BottomPercentage float64 `json:"bottom_percentage"`
	Opacity          int     `json:"opacity"`
	Bold             bool    `json:"bold"`
	Outline          float64 `json:"outline"`
	TimeOffset       float64 `json:"time_offset"`
}

func defaultDanmakuLayout() DanmakuLayout {
	return DanmakuLayout{Duration: 15, Font: "黑体", FontSize: 25, WidthRatio: 1.2, HorizontalGap: 20,
		LaneSize: 32, FloatPercentage: 0.5, BottomPercentage: 0.3, Opacity: 76, Bold: true, Outline: 0.8}
}

func (o DanmakuLayout) Settings() map[string]any {
	return map[string]any{
		"danmaku_duration": o.Duration, "danmaku_font": o.Font, "danmaku_font_size": o.FontSize,
		"danmaku_width_ratio": o.WidthRatio, "danmaku_horizontal_gap": o.HorizontalGap, "danmaku_lane_size": o.LaneSize,
		"danmaku_float_percentage": o.FloatPercentage, "danmaku_bottom_percentage": o.BottomPercentage,
		"danmaku_opacity": o.Opacity, "danmaku_bold": o.Bold, "danmaku_outline": o.Outline, "danmaku_time_offset": o.TimeOffset,
	}
}

func danmakuLayoutSetting(key string) bool {
	switch key {
	case danmakuLayoutKey, "danmaku_duration", "danmaku_font", "danmaku_font_size", "danmaku_width_ratio",
		"danmaku_horizontal_gap", "danmaku_lane_size", "danmaku_float_percentage", "danmaku_bottom_percentage",
		"danmaku_opacity", "danmaku_bold", "danmaku_outline", "danmaku_time_offset":
		return true
	}
	return false
}

func validateDanmakuLayoutSetting(key string, raw []byte) error {
	if key == danmakuLayoutKey {
		var options map[string]json.RawMessage
		if err := json.Unmarshal(raw, &options); err != nil || options == nil {
			return fmt.Errorf("%w: %s", ErrSettingValue, key)
		}
		for field, value := range options {
			flat := danmakuLayoutPrefix + field
			if flat != danmakuLayoutKey && danmakuLayoutSetting(flat) {
				if err := validateDanmakuLayoutSetting(flat, value); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if key == "danmaku_font" {
		var font string
		if json.Unmarshal(raw, &font) == nil && len(font) <= 128 && strings.TrimSpace(font) != "" &&
			!strings.ContainsAny(font, ",{}\\") && strings.IndexFunc(font, unicode.IsControl) == -1 {
			return nil
		}
	} else if key == "danmaku_bold" {
		var value *bool
		if json.Unmarshal(raw, &value) == nil && value != nil {
			return nil
		}
	} else if validDanmakuLayoutNumber(key, raw) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrSettingValue, key)
}

func validDanmakuLayoutNumber(key string, raw []byte) bool {
	var low, high float64
	switch key {
	case "danmaku_duration":
		low, high = 1, 60
	case "danmaku_font_size", "danmaku_lane_size", "danmaku_opacity":
		var n *int
		if json.Unmarshal(raw, &n) != nil || n == nil {
			return false
		}
		if key == "danmaku_opacity" {
			return *n >= 0 && *n <= 255
		}
		return *n >= 10 && *n <= 200
	case "danmaku_width_ratio":
		low, high = 0.1, 3
	case "danmaku_horizontal_gap":
		high = 500
	case "danmaku_float_percentage", "danmaku_bottom_percentage":
		high = 1
	case "danmaku_outline":
		high = 5
	case "danmaku_time_offset":
		low, high = -86400, 86400
	default:
		return false
	}
	var value *float64
	return json.Unmarshal(raw, &value) == nil && value != nil && *value >= low && *value <= high
}

func (db *DB) DanmakuLayout(ctx context.Context) (DanmakuLayout, error) {
	options := defaultDanmakuLayout()
	var raw string
	if err := db.SQL.QueryRowContext(ctx, `SELECT json_group_object(key_name,value_json)
		FROM config_items WHERE key_name GLOB 'danmaku_*'`).Scan(&raw); err != nil {
		return options, err
	}
	var settings map[string]string
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return options, err
	}
	if legacy, exists := settings[danmakuLayoutKey]; exists {
		if err := validateDanmakuLayoutSetting(danmakuLayoutKey, []byte(legacy)); err != nil {
			return options, err
		}
		if err := json.Unmarshal([]byte(legacy), &options); err != nil {
			return options, err
		}
	}
	overrides := make(map[string]json.RawMessage)
	for key, value := range settings {
		if key == danmakuLayoutKey || !danmakuLayoutSetting(key) {
			continue
		}
		if err := validateDanmakuLayoutSetting(key, []byte(value)); err != nil {
			return options, err
		}
		overrides[strings.TrimPrefix(key, danmakuLayoutPrefix)] = json.RawMessage(value)
	}
	encoded, err := json.Marshal(overrides)
	if err != nil {
		return options, err
	}
	err = json.Unmarshal(encoded, &options)
	options.Font = strings.TrimSpace(options.Font)
	return options, err
}
