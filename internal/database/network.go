package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"biligo/internal/network"
)

const networkProxyKey = "proxy"

func (db *DB) NetworkProxy(ctx context.Context) (string, error) {
	if db.ReadOnly {
		exists, err := db.HasTable(ctx, "config_items")
		if err != nil || !exists {
			return "", err
		}
	}
	var raw []byte
	err := db.SQL.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", networkProxyKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("无法读取网络代理设置")
	}
	return networkProxyAddress(raw)
}

func networkProxyAddress(raw []byte) (string, error) {
	var address *string
	if json.Unmarshal(raw, &address) != nil || address == nil {
		return "", fmt.Errorf("%w: %w", ErrSettingValue, network.ErrProxyURL)
	}
	return strings.TrimSpace(*address), nil
}

func decodeNetworkProxy(raw []byte) (string, error) {
	address, err := networkProxyAddress(raw)
	if err != nil {
		return "", err
	}
	if _, err := network.ParseProxy(address); err != nil {
		return "", fmt.Errorf("%w: %w", ErrSettingValue, err)
	}
	return address, nil
}
