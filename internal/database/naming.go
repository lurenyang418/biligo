package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"biligo/internal/naming"
)

func (db *DB) NamingSettings(ctx context.Context) (naming.Settings, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT key_name,value_json FROM config_items WHERE key_name IN (
		'video_name','page_name','multi_page_name','bangumi_name','folder_structure','bangumi_folder_name',
		'collection_folder_mode','collection_unified_name','time_format','multi_page_use_season_structure',
		'collection_use_season_structure','bangumi_use_season_structure')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := naming.DefaultSettings()
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var text string
		if json.Unmarshal([]byte(raw), &text) == nil && text == "" {
			continue
		}
		values[key] = json.RawMessage(raw)
	}
	return values, rows.Err()
}

func (db *DB) NamingMedia(ctx context.Context, page DownloadPage) (naming.Media, error) {
	result := naming.Media{
		VideoID: int(page.VideoID), PID: page.PID, BVID: page.BVID,
		Bangumi: page.EpisodeType == BangumiKind.EpisodeType(), Flat: page.Flat, EpisodeID: page.EpisodeID,
	}
	var pubtime, favtime string
	var height int32
	var aggregateSeason int
	upper := "0"
	if db.LegacyCatalog {
		upper = "COALESCE(v.upper_id,0)"
	}
	err := db.SQL.QueryRowContext(ctx, `SELECT v.name,p.name,v.upper_name,cast(v.pubtime AS TEXT),cast(v.favtime AS TEXT),
		COALESCE(v.season_number,1),(SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id)>1,
		v.collection_id IS NOT NULL,COALESCE(s.name,v.name),COALESCE(c.name,''),COALESCE(c.cover,''),COALESCE(CAST(s.season_id AS TEXT),''),
		COALESCE(NULLIF(v.source_id,0),v.collection_id,0),COALESCE(p.height,0),v.category,`+upper+`,
		CASE WHEN v.source_type=1 THEN
			COALESCE(NULLIF(v.episode_number,0),
				(SELECT count(*) FROM video other WHERE other.source_id=v.source_id AND other.source_type=1 AND
					COALESCE(other.season_number,1)=COALESCE(v.season_number,1) AND other.id<=v.id))
		WHEN v.collection_id IS NOT NULL THEN
			COALESCE(CASE WHEN c.aggregate_enabled=1 THEN NULLIF(v.episode_number,0) END,
				(SELECT count(*) FROM video other WHERE other.collection_id=v.collection_id AND other.id<=v.id))
		ELSE 1 END,
		v.source_type IS 1 AND EXISTS (
			SELECT 1 FROM video other WHERE other.source_type=1 AND other.source_id=v.source_id AND other.id<>v.id
				AND other.episode_number=v.episode_number
				AND CASE WHEN v.season_id IS NOT NULL AND other.season_id IS NOT NULL THEN other.season_id=v.season_id
					ELSE COALESCE(other.season_number,1)=COALESCE(v.season_number,1) END),
		COALESCE(c.aggregate_enabled,0),COALESCE(c.m_id,0),COALESCE(c.aggregate_season_number,0)
		FROM page p JOIN video v ON v.id=p.video_id
		LEFT JOIN video_source s ON s.id=v.source_id AND s.type=v.source_type
		LEFT JOIN collection c ON c.id=v.collection_id WHERE p.id=?`, page.ID).
		Scan(&result.Title, &result.PageTitle, &result.Author, &pubtime, &favtime, &result.Season, &result.MultiPage,
			&result.Collection, &result.Series, &result.CollectionTitle, &result.CollectionCover, &result.SeriesID,
			&result.SourceID, &height, &result.Category, &result.UpperID, &result.Episode, &result.EpisodeVariant,
			&result.CollectionAggregate, &result.CollectionMID, &aggregateSeason)
	if err != nil {
		return result, err
	}
	if height > 0 {
		result.Resolution = strconv.Itoa(int(height)) + "p"
	}
	result.CollectionAggregate = result.CollectionAggregate && page.EpisodeType == 0
	if result.CollectionAggregate {
		result.Season = max(1, aggregateSeason)
		var additional int
		err := db.SQL.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id AND sibling.pid<p.pid)
			+ COALESCE((SELECT sum(max(0,(SELECT count(*) FROM page part WHERE part.video_id=earlier.id)-1))
				FROM video earlier WHERE earlier.collection_id=v.collection_id AND earlier.deleted=0
				AND CASE WHEN v.episode_number>0 THEN earlier.episode_number<v.episode_number ELSE earlier.id<v.id END),0)
			FROM page p JOIN video v ON v.id=p.video_id WHERE p.id=?`, page.ID).Scan(&additional)
		if err != nil {
			return result, err
		}
		result.Episode += additional
	}
	if page.SubmissionID > 0 {
		if err := db.submissionNaming(ctx, page, &result); err != nil {
			return result, err
		}
	}
	beijing := time.FixedZone("UTC+8", 8*60*60)
	result.Published = namingTime(pubtime, db.LegacyCatalog, beijing)
	result.Favorited = namingTime(favtime, db.LegacyCatalog, beijing)
	return result, nil
}

func (db *DB) submissionNaming(ctx context.Context, page DownloadPage, result *naming.Media) error {
	err := db.SQL.QueryRowContext(ctx, `SELECT s.upper_name,s.upper_id,
		COALESCE(grouping.season_number,0),COALESCE(NULLIF(grouping.title,''),
			CASE WHEN NULLIF(trim(v.season_id),'') IS NOT NULL THEN '合集 '||trim(v.season_id) ELSE v.name END),COALESCE(grouping.cover,''),
		(SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id AND sibling.pid<=p.pid)
		+ CASE WHEN NULLIF(trim(v.season_id),'') IS NULL THEN 0 ELSE (
			SELECT count(*) FROM video earlier JOIN page part ON part.video_id=earlier.id
			WHERE earlier.submission_id=s.id AND trim(earlier.season_id)=trim(v.season_id) AND earlier.deleted=0 AND earlier.valid=1
			AND (earlier.pubtime<v.pubtime OR (earlier.pubtime=v.pubtime AND earlier.id<v.id))) END
		FROM page p JOIN video v ON v.id=p.video_id JOIN submission s ON s.id=v.submission_id
		LEFT JOIN biligo_submission_seasons grouping ON grouping.submission_id=s.id AND
			grouping.season_key=COALESCE(NULLIF(trim(v.season_id),''),'video:'||v.bvid)
		WHERE p.id=? AND (NULLIF(trim(v.season_id),'') IS NOT NULL OR (SELECT count(*) FROM page WHERE video_id=v.id)>1)`, page.ID).
		Scan(&result.SubmissionAuthor, &result.SubmissionMID, &result.SubmissionSeason, &result.SubmissionSeasonTitle,
			&result.SubmissionCover, &result.SubmissionEpisode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	result.SubmissionGroup = err == nil
	return err
}

func namingTime(value string, legacy bool, zone *time.Location) time.Time {
	unix, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		unix = catalogTimestamp(value, legacy)
	}
	if unix <= 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0).In(zone)
}
