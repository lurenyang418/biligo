package database

import (
	"context"
	"database/sql"
	"errors"

	"biligo/internal/bilibili"
)

type CollectionAggregation struct {
	Ref                  bilibili.CollectionRef
	Enabled, OldestFirst bool
	Season               int
}

func (db *DB) CollectionAggregation(ctx context.Context, id int32) (CollectionAggregation, error) {
	var result CollectionAggregation
	err := db.SQL.QueryRowContext(ctx, `SELECT m_id,s_id,type,aggregate_enabled,episode_order_strategy=1,
		COALESCE(aggregate_season_number,0) FROM collection WHERE id=?`, id).
		Scan(&result.Ref.MID, &result.Ref.SID, &result.Ref.Type, &result.Enabled, &result.OldestFirst, &result.Season)
	return result, err
}

// AssignCollectionSeason preserves a cached season and resolves collisions under
// the same SQLite write lock used to validate the worker's lease.
func (db *DB) AssignCollectionSeason(ctx context.Context, job Task, id int32, preferred int) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	var mid int64
	var path string
	var cached int
	err = tx.QueryRowContext(ctx, `SELECT m_id,path,COALESCE(aggregate_season_number,0)
		FROM collection WHERE id=? AND aggregate_enabled=1`, id).Scan(&mid, &path, &cached)
	if errors.Is(err, sql.ErrNoRows) || err == nil && cached > 0 {
		return nil
	}
	if err != nil {
		return err
	}
	var legacyMapping bool
	if db.LegacyCatalog {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='collection_season_mapping' AND type='table')").Scan(&legacyMapping); err != nil {
			return err
		}
	}
	if preferred <= 0 && legacyMapping {
		err = tx.QueryRowContext(ctx, "SELECT season_id FROM collection_season_mapping WHERE collection_id=? AND up_mid=? AND season_id>0", id, mid).Scan(&preferred)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var highest int
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(aggregate_season_number),0),
		COALESCE(max(aggregate_season_number=?),0) FROM collection WHERE m_id=? AND path=? AND id<>?`,
		preferred, mid, path, id).Scan(&highest, &taken); err != nil {
		return err
	}
	if preferred <= 0 || taken {
		preferred = max(0, highest) + 1
	}
	if _, err := tx.ExecContext(ctx, "UPDATE collection SET aggregate_season_number=? WHERE id=?", preferred, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) RecordCollectionEpisodeOrder(ctx context.Context, job Task, id int32, ordered []string) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE video SET episode_number=? WHERE collection_id=? AND bvid=?
		AND (episode_number IS NULL OR episode_number<>?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for index, bvid := range ordered {
		episode := index + 1
		if _, err := stmt.ExecContext(ctx, episode, id, bvid, episode); err != nil {
			return err
		}
	}
	return tx.Commit()
}
