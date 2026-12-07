package database

import "context"

// Page status represents each operation in a three-bit slot. Subtitle is slot 4.
const subtitleStatusMask = 7 << 12

func (p DownloadPage) NeedsSubtitles() bool {
	return p.DownloadSubtitle && p.Status&subtitleStatusMask != subtitleStatusMask
}

func (db *DB) RecordPageSubtitles(ctx context.Context, job Task, page DownloadPage, path string, success bool) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	state := subtitleStatusMask
	if !success {
		// Failures remain retryable and never replace an already-complete slot.
		state = 1 << 12
	}
	result, err := tx.ExecContext(ctx, `UPDATE page SET download_status=CASE WHEN (download_status & ?)=? THEN download_status
        ELSE (download_status & ~?) | ? END WHERE id=? AND cid=? AND path=?`,
		subtitleStatusMask, subtitleStatusMask, subtitleStatusMask, state, page.ID, page.CID, path)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return ErrDownloadUnavailable
	}
	return tx.Commit()
}
