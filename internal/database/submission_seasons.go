package database

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"biligo/internal/bilibili"
)

const submissionSeasonsVersion = "submission-seasons-v1"
const submissionSeasonsSchema = `CREATE TABLE biligo_submission_seasons (
	submission_id INTEGER NOT NULL, season_key TEXT NOT NULL, season_number INTEGER,
	title TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '',
	PRIMARY KEY(submission_id, season_key), UNIQUE(submission_id, season_number)
)`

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
	rows, err := db.SQL.QueryContext(ctx, "SELECT bvid,season_id FROM video WHERE submission_id=?", id)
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
		FROM video v WHERE v.submission_id=? AND v.deleted=0 AND v.valid=1 AND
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
	var legacyMapping bool
	if db.LegacyCatalog && len(keys) > 0 {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='collection_season_mapping' AND type='table')").Scan(&legacyMapping); err != nil {
			return err
		}
	}
	// Reserve all recoverable legacy numbers before filling gaps for new seasons.
	if legacyMapping {
		for _, key := range keys {
			numeric, err := strconv.ParseInt(key, 10, 32)
			if err != nil || numeric <= 0 {
				continue
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO biligo_submission_seasons(submission_id,season_key,season_number)
				SELECT ?,?,m.season_id FROM collection_season_mapping m JOIN submission s ON s.id=? AND s.upper_id=m.up_mid
				WHERE m.collection_id=? AND m.season_id>0 AND NOT EXISTS (SELECT 1 FROM biligo_submission_seasons
					WHERE submission_id=? AND season_number=m.season_id)
				ORDER BY m.id LIMIT 1 ON CONFLICT(submission_id,season_key) DO UPDATE SET season_number=excluded.season_number`,
				id, key, id, numeric, id)
			if err != nil {
				return err
			}
		}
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
