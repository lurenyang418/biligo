package database

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"biligo/internal/network"
)

const (
	rateLimitKey    = "rate_limit"
	rateDurationKey = "rate_duration"
)

func validateRateSetting(key string, raw []byte) error {
	minimum, maximum := 0, 100
	if key == rateDurationKey {
		minimum, maximum = 100, int(network.MaxRequestWindow/time.Millisecond)
	}
	var n *int
	if json.Unmarshal(raw, &n) != nil || n == nil || *n < minimum || *n > maximum {
		return fmt.Errorf("%w: %s 必须在 %d 到 %d 之间", ErrSettingValue, key, minimum, maximum)
	}
	return nil
}

func (db *DB) BiliRequestRate(ctx context.Context) (network.RequestRate, error) {
	rate := network.RequestRate{Limit: 4, Window: 250 * time.Millisecond}
	if db.ReadOnly {
		exists, err := db.HasTable(ctx, "config_items")
		if err != nil || !exists {
			return rate, err
		}
	}
	var legacy, limit, duration []byte
	err := db.SQL.QueryRowContext(ctx, `SELECT
		(SELECT value_json FROM config_items WHERE key_name='concurrent_limit'),
		(SELECT value_json FROM config_items WHERE key_name='rate_limit'),
		(SELECT value_json FROM config_items WHERE key_name='rate_duration')`).Scan(&legacy, &limit, &duration)
	if err != nil {
		return rate, err
	}
	if len(legacy) > 0 {
		var config struct {
			Rate json.RawMessage `json:"rate_limit"`
		}
		if json.Unmarshal(legacy, &config) == nil {
			if string(config.Rate) == "null" {
				rate.Limit = 0
			} else if len(config.Rate) > 0 {
				var nested struct {
					Limit    json.RawMessage `json:"limit"`
					Duration json.RawMessage `json:"duration"`
				}
				if json.Unmarshal(config.Rate, &nested) == nil {
					applyRequestRate(&rate, nested.Limit, nested.Duration)
				}
			}
		}
	}
	applyRequestRate(&rate, limit, duration)
	return rate, nil
}

func applyRequestRate(rate *network.RequestRate, limit, duration []byte) {
	if len(limit) > 0 && validateRateSetting(rateLimitKey, limit) == nil {
		_ = json.Unmarshal(limit, &rate.Limit)
	}
	if len(duration) > 0 && validateRateSetting(rateDurationKey, duration) == nil {
		var ms int
		_ = json.Unmarshal(duration, &ms)
		rate.Window = time.Duration(ms) * time.Millisecond
	}
}
