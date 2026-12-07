package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"biligo/internal/notification"
)

const notificationKey = "notification"

func (db *DB) NotificationConfig(ctx context.Context) (notification.Config, error) {
	raw, err := readNotification(ctx, db.SQL)
	if err != nil {
		return notification.Config{}, err
	}
	return notification.ReadConfig(raw)
}

func readNotification(ctx context.Context, reader settingReader) ([]byte, error) {
	var raw []byte
	err := reader.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name=?", notificationKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return raw, err
}

func (db *DB) PatchNotificationConfig(ctx context.Context, patch []byte) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := readNotification(ctx, tx)
	if err != nil {
		return err
	}
	current, err := notification.ReadConfig(raw)
	if err != nil {
		return err
	}
	config, err := notification.ApplyPatch(current, patch)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrSettingValue, err)
	}
	if config == current {
		return nil
	}

	encoded, err := json.Marshal(config)
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		// Newer fields carried over from hei remain in the database.
		var merged map[string]json.RawMessage
		if err := json.Unmarshal(raw, &merged); err != nil {
			return err
		}
		if err := json.Unmarshal(encoded, &merged); err != nil {
			return err
		}
		encoded, err = json.Marshal(merged)
		if err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.DateTime)
	if db.LegacyCatalog {
		now = legacyTimestamp(time.Now().Unix())
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json,updated_at)
		VALUES(?,?,?) ON CONFLICT(key_name) DO UPDATE
		SET value_json=excluded.value_json,updated_at=excluded.updated_at`, notificationKey, string(encoded), now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_changes(key_name,old_value,new_value,changed_at)
		VALUES (?,CASE WHEN ? THEN '"[redacted]"' ELSE NULL END,'"[redacted]"',?)`, notificationKey, len(raw) > 0, now); err != nil {
		return err
	}
	return tx.Commit()
}
