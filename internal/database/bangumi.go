package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"biligo/internal/bilibili"
)

type EpisodeSourceOptions struct {
	SeasonID  string
	EpisodeID *string
	MediaID   *string
	Selected  []string
	All       bool
}

func encodedSeasons(ids []string) any {
	if len(ids) == 0 {
		return nil
	}
	raw, _ := json.Marshal(ids)
	return string(raw)
}

func (db *DB) CreateBangumi(ctx context.Context, name, path string, bangumi EpisodeSourceOptions, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, BangumiKind, 0, name, path, options, CollectionOptions{}, SubmissionOptions{}, bangumi)
}

func (db *DB) CreatePugv(ctx context.Context, name, path, season string, episode *string, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, PugvKind, 0, name, path, options, CollectionOptions{}, SubmissionOptions{}, EpisodeSourceOptions{SeasonID: season, EpisodeID: episode})
}

func (db *DB) MergeBangumi(ctx context.Context, id int32, name, path string, incoming EpisodeSourceOptions) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current string
	var all, enabled bool
	var selected []byte
	err = tx.QueryRowContext(ctx, `UPDATE video_source SET cached_episodes=NULL,cache_updated_at=NULL
		WHERE type=1 AND id=? RETURNING COALESCE(season_id,''),COALESCE(download_all_seasons,0),enabled,selected_seasons`, id).
		Scan(&current, &all, &enabled, &selected)
	if err != nil {
		return err
	}
	var seasons []string
	if len(selected) > 0 && json.Unmarshal(selected, &seasons) != nil {
		return errors.New("番剧来源的季度配置无效")
	}
	all = all || incoming.All
	newIDs := incoming.Selected
	if !all {
		newIDs = append([]string{current}, newIDs...)
	}
	for _, sid := range newIDs {
		if sid != "" && !slices.Contains(seasons, sid) {
			seasons = append(seasons, sid)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE video_source SET
		name=COALESCE(NULLIF(?,''),name),path=COALESCE(NULLIF(?,''),path),
		season_id=COALESCE(NULLIF(season_id,''),?),download_all_seasons=?,selected_seasons=?
		WHERE id=? AND type=1`, name, path, incoming.SeasonID, all, encodedSeasons(seasons), id); err != nil {
		return err
	}
	if err := replaceSourceScan(ctx, tx, BangumiKind, id, enabled); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) EpisodeScanSource(ctx context.Context, kind ScanSourceKind, id int32) (EpisodeSourceOptions, bool, error) {
	var source EpisodeSourceOptions
	var selected []byte
	var enabled bool
	err := db.SQL.QueryRowContext(ctx, `SELECT COALESCE(season_id,''),media_id,selected_seasons,COALESCE(download_all_seasons,0),
		enabled,ep_id FROM video_source WHERE id=? AND type=?`, id, kind.EpisodeType()).
		Scan(&source.SeasonID, &source.MediaID, &selected, &source.All, &enabled, &source.EpisodeID)
	if err == nil && len(selected) > 0 {
		err = json.Unmarshal(selected, &source.Selected)
	}
	if kind == BangumiKind && source.SeasonID == "" && source.EpisodeID != nil {
		source.SeasonID = "ep" + *source.EpisodeID
	}
	return source, enabled, err
}

func (db *DB) SaveEpisode(ctx context.Context, job Task, kind ScanSourceKind, sourceID int32, ep bilibili.Episode) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	var enabled bool
	episodeType := kind.EpisodeType()
	if err := tx.QueryRowContext(ctx, "SELECT enabled FROM video_source WHERE id=? AND type=?", sourceID, episodeType).Scan(&enabled); err != nil || !enabled {
		return err
	}
	pubtime := timeField(ep.Published)
	if db.LegacyCatalog {
		pubtime = legacyTimestamp(ep.Published)
	}
	var videoID int64
	err = tx.QueryRowContext(ctx, `UPDATE video SET name=?,cover=?,intro=?,pubtime=?,season_number=COALESCE(NULLIF(?,0),season_number),
		upper_name=COALESCE(NULLIF(?,''),upper_name),season_id=COALESCE(NULLIF(?,''),season_id),
		episode_number=COALESCE(NULLIF(?,0),episode_number)
		WHERE id=(SELECT id FROM video WHERE source_id=? AND source_type=? AND ep_id=? ORDER BY id LIMIT 1)
		RETURNING id`, ep.Title, ep.Cover, ep.Description, pubtime, ep.Season, ep.UpperName, ep.SeasonID, ep.Number, sourceID, episodeType, ep.ID).Scan(&videoID)
	created := errors.Is(err, sql.ErrNoRows)
	if created {
		columns := "bvid,name,cover,intro,pubtime,season_number,source_id,source_type,ep_id,category,upper_name,season_id,episode_number"
		values := "?,?,?,?,?,NULLIF(?,0),?,?,?,1,?,NULLIF(?,''),NULLIF(?,0)"
		args := []any{ep.BVID, ep.Title, ep.Cover, ep.Description, pubtime, ep.Season, sourceID, episodeType, ep.ID, ep.UpperName, ep.SeasonID, ep.Number}
		if db.LegacyCatalog {
			columns += ",upper_id,upper_face,path,ctime,favtime,valid,download_status"
			values += ",0,'','',?,?,1,0"
			args = append(args, pubtime, pubtime)
		}
		err = tx.QueryRowContext(ctx, "INSERT INTO video("+columns+") VALUES("+values+") RETURNING id", args...).Scan(&videoID)
	}
	if err != nil {
		return err
	}
	if err := db.restoreListedVideo(ctx, tx, kind, sourceID, videoID); err != nil {
		return err
	}
	var stillDeleted bool
	if err := tx.QueryRowContext(ctx, "SELECT deleted FROM video WHERE id=?", videoID).Scan(&stillDeleted); err != nil {
		return err
	}
	if stillDeleted {
		return tx.Commit()
	}
	if created {
		if err := recordScanDiscovery(ctx, tx, job.ID, videoID); err != nil {
			return err
		}
	}
	columns, values := "video_id,pid,cid,name,duration,image", "?,1,?,?,?,?"
	if db.LegacyCatalog {
		columns += ",download_status"
		values += ",0"
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO page("+columns+") VALUES("+values+`)
		ON CONFLICT(video_id,pid) DO UPDATE SET
		cid=CASE WHEN page.path IS NULL THEN excluded.cid ELSE page.cid END,
		name=CASE WHEN page.path IS NULL THEN excluded.name ELSE page.name END,
		duration=CASE WHEN page.path IS NULL THEN excluded.duration ELSE page.duration END,
		image=CASE WHEN page.path IS NULL THEN excluded.image ELSE page.image END`,
		videoID, ep.CID, ep.Title, ep.Duration, ep.Cover); err != nil {
		return err
	}
	return tx.Commit()
}
