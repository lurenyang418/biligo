package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"biligo/internal/bilibili"
)

var ErrCredentialReadOnly = errors.New("旧数据库以只读模式打开，无法修改 B 站凭证")

func (db *DB) Credential(ctx context.Context) (bilibili.Credential, error) {
	var credential bilibili.Credential
	var raw string
	err := db.SQL.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name='credential'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return credential, nil
	}
	if err != nil {
		return credential, err
	}
	if json.Unmarshal([]byte(raw), &credential) != nil {
		return bilibili.Credential{}, errors.New("invalid stored account credential")
	}
	return credential, nil
}

func (db *DB) HasCredential(ctx context.Context) (bool, error) {
	credential, err := db.Credential(ctx)
	return credential.Complete(), err
}

func (db *DB) SaveCredential(ctx context.Context, credential *bilibili.Credential) error {
	if db.ReadOnly {
		return ErrCredentialReadOnly
	}
	encoded, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json,updated_at) VALUES('credential',?,CURRENT_TIMESTAMP)
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=CURRENT_TIMESTAMP`, string(encoded)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM config_items WHERE key_name=?", pendingCredentialConfirmation); err != nil {
		return err
	}
	if err := recordCredentialChange(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func recordCredentialChange(ctx context.Context, tx *sql.Tx) error {
	// Keep the change record without making a second persistent copy of secrets.
	_, err := tx.ExecContext(ctx, `INSERT INTO config_changes(key_name,new_value) VALUES('credential',?)`, `"[redacted]"`)
	return err
}
