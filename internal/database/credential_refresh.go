package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"biligo/internal/bilibili"
)

const credentialRefreshLease = "biligo_credential_refresh_lease"
const pendingCredentialConfirmation = "biligo_credential_pending_confirmation"

var ErrCredentialRefreshBusy = errors.New("B 站凭证正在刷新")
var ErrCredentialChanged = errors.New("B 站凭证已变更，请重新检查")

type CredentialRefresh struct {
	Credential bilibili.Credential
	Present    bool
	OldToken   string

	lease string
	raw   string
}

func (db *DB) BeginCredentialRefresh(ctx context.Context) (CredentialRefresh, error) {
	var refresh CredentialRefresh
	if db.ReadOnly {
		return refresh, ErrCredentialReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return refresh, err
	}
	defer tx.Rollback()
	refresh.lease = rand.Text()
	now := time.Now()
	result, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json) VALUES (?,json_object('id',?,'expires',?))
		ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json
		WHERE json_extract(config_items.value_json,'$.expires')<=?`,
		credentialRefreshLease, refresh.lease, now.Add(90*time.Second).UnixMilli(), now.UnixMilli())
	if err != nil {
		return refresh, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return refresh, err
		}
		return refresh, ErrCredentialRefreshBusy
	}
	var raw, pending sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT (SELECT value_json FROM config_items WHERE key_name='credential'),
		(SELECT value_json FROM config_items WHERE key_name=?)`, pendingCredentialConfirmation).Scan(&raw, &pending)
	if err != nil {
		return refresh, err
	}
	var credential *bilibili.Credential
	if raw.Valid && json.Unmarshal([]byte(raw.String), &credential) != nil {
		return refresh, errors.New("已存储的 B 站凭证格式无效")
	}
	if credential != nil {
		refresh.Credential, refresh.Present, refresh.raw = *credential, true, raw.String
	}
	if pending.Valid && (json.Unmarshal([]byte(pending.String), &refresh.OldToken) != nil || refresh.OldToken == "" || !refresh.Present) {
		return refresh, errors.New("已存储的 B 站凭证刷新状态无效")
	}
	return refresh, tx.Commit()
}

func (db *DB) ReleaseCredentialRefresh(ctx context.Context, refresh CredentialRefresh) error {
	_, err := db.SQL.ExecContext(ctx, `DELETE FROM config_items WHERE key_name=? AND json_extract(value_json,'$.id')=?`,
		credentialRefreshLease, refresh.lease)
	return err
}

func (db *DB) StageRefreshedCredential(ctx context.Context, refresh *CredentialRefresh, next *bilibili.Credential) error {
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	previousToken, err := json.Marshal(refresh.Credential.ACTimeValue)
	if err != nil {
		return err
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE config_items SET value_json=?,updated_at=CURRENT_TIMESTAMP
		WHERE key_name='credential' AND value_json=? AND EXISTS (
		SELECT 1 FROM config_items WHERE key_name=? AND json_extract(value_json,'$.id')=?
		AND json_extract(value_json,'$.expires')>?)`,
		string(encoded), refresh.raw, credentialRefreshLease, refresh.lease, time.Now().UnixMilli())
	if err := requireCredentialMatch(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO config_items(key_name,value_json) VALUES (?,?)",
		pendingCredentialConfirmation, string(previousToken)); err != nil {
		return err
	}
	if err := recordCredentialChange(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	refresh.raw, refresh.OldToken, refresh.Credential = string(encoded), refresh.Credential.ACTimeValue, *next
	return nil
}

func (db *DB) FinishCredentialRefresh(ctx context.Context, refresh CredentialRefresh) error {
	result, err := db.SQL.ExecContext(ctx, `DELETE FROM config_items WHERE key_name=?
		AND EXISTS (SELECT 1 FROM config_items WHERE key_name='credential' AND value_json=?)
		AND EXISTS (SELECT 1 FROM config_items WHERE key_name=? AND json_extract(value_json,'$.id')=?
		AND json_extract(value_json,'$.expires')>?)`,
		pendingCredentialConfirmation, refresh.raw, credentialRefreshLease, refresh.lease, time.Now().UnixMilli())
	return requireCredentialMatch(result, err)
}

func requireCredentialMatch(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		if err != nil {
			return err
		}
		return ErrCredentialChanged
	}
	return nil
}
