package database

import (
	"context"
	"database/sql"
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
	var enabled bool
	var metaRaw []byte
	err = tx.QueryRowContext(ctx, `SELECT enabled, meta_json FROM source WHERE id=? AND kind=?`, id, string(BangumiKind)).
		Scan(&enabled, &metaRaw)
	if err != nil {
		return err
	}
	meta := decodeSourceMeta(metaRaw)
	current := ""
	if meta.SeasonID != nil {
		current = *meta.SeasonID
	}
	all := (meta.DownloadAllSeasons != nil && *meta.DownloadAllSeasons) || incoming.All
	seasons := meta.SelectedSeasons
	newIDs := incoming.Selected
	if !all {
		newIDs = append([]string{current}, newIDs...)
	}
	for _, sid := range newIDs {
		if sid != "" && !slices.Contains(seasons, sid) {
			seasons = append(seasons, sid)
		}
	}
	if current == "" && incoming.SeasonID != "" {
		s := incoming.SeasonID
		meta.SeasonID = &s
	}
	meta.DownloadAllSeasons = &all
	if len(seasons) > 0 {
		meta.SelectedSeasons = seasons
	} else {
		meta.SelectedSeasons = nil
	}
	extKey := sourceExternalKey(BangumiKind, meta)
	if _, err := tx.ExecContext(ctx, `UPDATE source SET
		name=COALESCE(NULLIF(?,''),name), path=COALESCE(NULLIF(?,''),path),
		external_key=COALESCE(NULLIF(?,''),external_key), meta_json=?
		WHERE id=? AND kind=?`, name, path, extKey, encodeSourceMeta(meta), id, string(BangumiKind)); err != nil {
		return err
	}
	if err := replaceSourceScan(ctx, tx, BangumiKind, id, enabled); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) EpisodeScanSource(ctx context.Context, kind ScanSourceKind, id int32) (EpisodeSourceOptions, bool, error) {
	var source EpisodeSourceOptions
	var enabled bool
	var metaRaw []byte
	err := db.SQL.QueryRowContext(ctx, `SELECT enabled, meta_json FROM source WHERE id=? AND kind=?`, id, string(kind)).
		Scan(&enabled, &metaRaw)
	if err != nil {
		return source, false, err
	}
	meta := decodeSourceMeta(metaRaw)
	if meta.SeasonID != nil {
		source.SeasonID = *meta.SeasonID
	}
	source.MediaID = meta.MediaID
	source.EpisodeID = meta.EpisodeID
	if meta.DownloadAllSeasons != nil {
		source.All = *meta.DownloadAllSeasons
	}
	source.Selected = meta.SelectedSeasons
	if kind == BangumiKind && source.SeasonID == "" && source.EpisodeID != nil {
		source.SeasonID = "ep" + *source.EpisodeID
	}
	return source, enabled, nil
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
	if err := tx.QueryRowContext(ctx, "SELECT enabled FROM source WHERE id=? AND kind=?", sourceID, string(kind)).Scan(&enabled); err != nil || !enabled {
		return err
	}
	pubtime := timeField(ep.Published)
	var videoID int64
	err = tx.QueryRowContext(ctx, `UPDATE video SET name=?,cover=?,intro=?,pubtime=?,season_number=COALESCE(NULLIF(?,0),season_number),
		upper_name=COALESCE(NULLIF(?,''),upper_name),season_id=COALESCE(NULLIF(?,''),season_id),
		episode_number=COALESCE(NULLIF(?,0),episode_number)
		WHERE id=(SELECT id FROM video WHERE source_id=? AND ep_id=? ORDER BY id LIMIT 1)
		RETURNING id`, ep.Title, ep.Cover, ep.Description, pubtime, ep.Season, ep.UpperName, ep.SeasonID, ep.Number, sourceID, ep.ID).Scan(&videoID)
	created := errors.Is(err, sql.ErrNoRows)
	if created {
		err = tx.QueryRowContext(ctx, `INSERT INTO video(source_id,bvid,ep_id,name,cover,intro,pubtime,season_number,category,upper_name,season_id,episode_number)
			VALUES(?,?,?,?,?,?,?,NULLIF(?,0),1,?,NULLIF(?,''),NULLIF(?,0)) RETURNING id`,
			sourceID, ep.BVID, ep.ID, ep.Title, ep.Cover, ep.Description, pubtime, ep.Season, ep.UpperName, ep.SeasonID, ep.Number).Scan(&videoID)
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO page(video_id,pid,cid,name,duration,image) VALUES(?,1,?,?,?,?)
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
