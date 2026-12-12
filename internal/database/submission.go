package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type SubmissionCheckpoint struct {
	Page              int             `json:"page"`
	Index             int             `json:"index"`
	Offset            string          `json:"offset,omitempty"`
	PageDigest        [32]byte        `json:"page_digest"`
	PolicyDigest      [32]byte        `json:"policy_digest"`
	Remaining         map[string]bool `json:"remaining"`
	DeferredDownloads map[string]bool `json:"deferred_downloads,omitempty"`
	Latest            int64           `json:"latest"`
	Done              int64           `json:"done"`
}

func (db *DB) ReadSubmissionCheckpoint(ctx context.Context, job Task) (*SubmissionCheckpoint, error) {
	var raw sql.NullString
	err := db.SQL.QueryRowContext(ctx, `SELECT json_extract(task_data,'$.submission_checkpoint') FROM task_queue
		WHERE public_id=? AND task_type=? AND lease_token=? AND status='processing' AND cancel_requested=0 AND lease_until>?`,
		job.ID, SyncSubmissionTask, job.Lease, time.Now().UnixMilli()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrLeaseLost
	}
	if err != nil || !raw.Valid {
		return nil, err
	}
	var checkpoint SubmissionCheckpoint
	if err := json.Unmarshal([]byte(raw.String), &checkpoint); err != nil {
		return nil, err
	}
	return &checkpoint, nil
}

// SaveSubmissionCheckpoint only advances the scan currently holding the lease.
func (db *DB) SaveSubmissionCheckpoint(ctx context.Context, job Task, checkpoint SubmissionCheckpoint) error {
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	result, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET task_data=json_set(task_data,'$.submission_checkpoint',json(?)),
		progress_done=?,updated_at=CURRENT_TIMESTAMP WHERE public_id=? AND task_type=? AND lease_token=?
		AND status='processing' AND cancel_requested=0 AND lease_until>?`,
		string(raw), checkpoint.Done, job.ID, SyncSubmissionTask, job.Lease, time.Now().UnixMilli())
	return requireOwned(result, err)
}

func (db *DB) SetSubmissionSelection(ctx context.Context, id int32, selected []string) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var enabled bool
	var metaRaw []byte
	err = tx.QueryRowContext(ctx, `SELECT enabled, meta_json FROM source WHERE id=? AND kind=?`, id, string(SubmissionKind)).Scan(&enabled, &metaRaw)
	if err != nil {
		return err
	}
	meta := decodeSourceMeta(metaRaw)
	if len(selected) != 0 {
		meta.SelectedVideos = selected
	} else {
		meta.SelectedVideos = nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE source SET meta_json=?, no_update_streak=0 WHERE id=? AND kind=?`,
		encodeSourceMeta(meta), id, string(SubmissionKind)); err != nil {
		return err
	}
	if err := replaceSourceScan(ctx, tx, SubmissionKind, id, enabled); err != nil {
		return err
	}
	return tx.Commit()
}

func updateSubmissionScanMode(ctx context.Context, tx *sql.Tx, id int32, dynamic bool) error {
	var enabled bool
	var metaRaw []byte
	err := tx.QueryRowContext(ctx, `SELECT enabled, meta_json FROM source WHERE id=? AND kind=?`, id, string(SubmissionKind)).Scan(&enabled, &metaRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	meta := decodeSourceMeta(metaRaw)
	current := meta.UseDynamicAPI != nil && *meta.UseDynamicAPI
	if current == dynamic {
		return nil
	}
	d := dynamic
	meta.UseDynamicAPI = &d
	if _, err := tx.ExecContext(ctx, `UPDATE source SET meta_json=?, no_update_streak=0 WHERE id=? AND kind=?`,
		encodeSourceMeta(meta), id, string(SubmissionKind)); err != nil {
		return err
	}
	return replaceSourceScan(ctx, tx, SubmissionKind, id, enabled)
}

func replaceSourceScan(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32, enabled bool) error {
	spec := scanSourceSpec(kind, id)
	// Retire the stale lease in the same transaction as the selection change.
	// Catalog writes from a previous scan then fail their lease check.
	if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET status='cancelled',cancel_requested=1,
		lease_token=NULL,lease_until=NULL,updated_at=CURRENT_TIMESTAMP
		WHERE task_type=? AND dedupe_key=? AND (status='processing' OR (NOT ? AND status='pending'))`, spec.Type, spec.DedupeKey, enabled); err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	if kind == SubmissionKind {
		// A scan interrupted by a pause may already be pending with a saved position.
		if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET task_data=json_remove(task_data,'$.submission_checkpoint')
			WHERE task_type=? AND dedupe_key=? AND status='pending'`, spec.Type, spec.DedupeKey); err != nil {
			return err
		}
	}
	return enqueueSingleScan(ctx, tx, kind, id)
}
