package database

import (
	"context"
	"database/sql"
	"errors"

	"biligo/internal/bilibili"
)

func recordSubmissionMembership(ctx context.Context, tx *sql.Tx, source ScanSource, videoID int64, item bilibili.FavoriteVideo, video bilibili.Video) error {
	membership := video.SubmissionMembership(source.Submission.UID, item.SeasonID)
	if _, err := tx.ExecContext(ctx, `UPDATE video SET season_id=COALESCE(NULLIF(?,''),season_id,''),
		episode_number=CASE WHEN ?<>'' AND ?<>COALESCE(season_id,'') THEN NULLIF(?,0)
			ELSE COALESCE(NULLIF(?,0),episode_number) END WHERE id=?`,
		membership.Key, membership.Key, membership.Key, membership.Episode, membership.Episode, videoID); err != nil {
		return err
	}
	if membership.Key == "" || membership.Title == "" && membership.Cover == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO biligo_submission_seasons(submission_id,season_key,title,cover) VALUES(?,?,?,?)
		ON CONFLICT(submission_id,season_key) DO UPDATE SET title=COALESCE(NULLIF(excluded.title,''),title),
			cover=COALESCE(NULLIF(excluded.cover,''),cover)`, source.ID, membership.Key, membership.Title, membership.Cover)
	return err
}

func (db *DB) SubmissionMembershipKeys(ctx context.Context, id int32) (map[string]*string, error) {
	rows, err := db.SQL.QueryContext(ctx, "SELECT bvid,season_id FROM video WHERE source_id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make(map[string]*string)
	for rows.Next() {
		var bvid string
		var key *string
		if err := rows.Scan(&bvid, &key); err != nil {
			return nil, err
		}
		keys[bvid] = key
	}
	return keys, rows.Err()
}

// PrepareSubmissionSeasons allocates missing seasons in publication order.
// A later upload or rescan can add a season without renumbering an existing one.
func (db *DB) PrepareSubmissionSeasons(ctx context.Context, job Task, id int32) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `WITH candidates AS (
		SELECT COALESCE(NULLIF(trim(v.season_id),''),'video:'||v.bvid) AS season_key,
			NULLIF(CAST(v.pubtime AS TEXT),'') AS published
		FROM video v WHERE v.source_id=? AND v.deleted=0 AND v.valid=1 AND
			(NULLIF(trim(v.season_id),'') IS NOT NULL OR (SELECT count(*) FROM page WHERE video_id=v.id)>1)
	)
	SELECT c.season_key FROM candidates c LEFT JOIN biligo_submission_seasons s
		ON s.submission_id=? AND s.season_key=c.season_key
	WHERE s.season_number IS NULL GROUP BY c.season_key
	ORDER BY min(c.published) IS NULL, min(c.published), c.season_key`, id, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return err
		}
		keys = append(keys, key)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO biligo_submission_seasons(submission_id,season_key,season_number)
			VALUES(?, ?, (SELECT COALESCE(max(season_number),0)+1 FROM biligo_submission_seasons WHERE submission_id=?))
			ON CONFLICT(submission_id,season_key) DO UPDATE SET season_number=excluded.season_number WHERE season_number IS NULL`, id, key, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
