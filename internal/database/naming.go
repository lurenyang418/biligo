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
	var pubtime, favtime, sourceKind, sourceName string
	var metaRaw []byte
	var height int32
	err := db.SQL.QueryRowContext(ctx, `SELECT v.name, p.name, v.upper_name, cast(v.pubtime AS TEXT), cast(v.favtime AS TEXT),
		COALESCE(v.season_number,1), (SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id)>1,
		COALESCE(s.kind,''), COALESCE(s.name,''), COALESCE(s.meta_json,'{}'), COALESCE(s.id,0),
		COALESCE(p.height,0), v.category,
		CASE WHEN s.kind='bangumi' THEN
			COALESCE(NULLIF(v.episode_number,0),
				(SELECT count(*) FROM video other WHERE other.source_id=v.source_id AND
					COALESCE(other.season_number,1)=COALESCE(v.season_number,1) AND other.id<=v.id))
		WHEN s.kind='collection' THEN
			(SELECT count(*) FROM video other WHERE other.source_id=v.source_id AND other.id<=v.id)
		ELSE 1 END,
		s.kind='bangumi' AND EXISTS (
			SELECT 1 FROM video other WHERE other.source_id=v.source_id AND other.id<>v.id
				AND other.episode_number=v.episode_number
				AND CASE WHEN v.season_id IS NOT NULL AND other.season_id IS NOT NULL THEN other.season_id=v.season_id
					ELSE COALESCE(other.season_number,1)=COALESCE(v.season_number,1) END)
		FROM page p JOIN video v ON v.id=p.video_id
		LEFT JOIN source s ON s.id=v.source_id WHERE p.id=?`, page.ID).
		Scan(&result.Title, &result.PageTitle, &result.Author, &pubtime, &favtime, &result.Season, &result.MultiPage,
			&sourceKind, &sourceName, &metaRaw, &result.SourceID,
			&height, &result.Category, &result.Episode, &result.EpisodeVariant)
	if err != nil {
		return result, err
	}
	meta := decodeSourceMeta(metaRaw)
	switch ScanSourceKind(sourceKind) {
	case BangumiKind, PugvKind:
		if sourceName != "" {
			result.Series = sourceName
		} else {
			result.Series = result.Title
		}
		if meta.SeasonID != nil {
			result.SeriesID = *meta.SeasonID
		}
	case CollectionKind:
		result.Collection = true
		result.Series = result.Title
		result.CollectionTitle = sourceName
		if meta.Cover != nil {
			result.CollectionCover = *meta.Cover
		}
		if meta.MID != nil {
			result.CollectionMID = *meta.MID
		}
	default:
		result.Series = result.Title
	}
	if height > 0 {
		result.Resolution = strconv.Itoa(int(height)) + "p"
	}
	if page.SubmissionID > 0 {
		if err := db.submissionNaming(ctx, page, &result); err != nil {
			return result, err
		}
	}
	beijing := time.FixedZone("UTC+8", 8*60*60)
	result.Published = namingTime(pubtime, beijing)
	result.Favorited = namingTime(favtime, beijing)
	return result, nil
}

func (db *DB) submissionNaming(ctx context.Context, page DownloadPage, result *naming.Media) error {
	var metaRaw []byte
	err := db.SQL.QueryRowContext(ctx, `SELECT s.name, s.meta_json,
		COALESCE(grouping.season_number,0), COALESCE(NULLIF(grouping.title,''),
			CASE WHEN NULLIF(trim(v.season_id),'') IS NOT NULL THEN '合集 '||trim(v.season_id) ELSE v.name END), COALESCE(grouping.cover,''),
		(SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id AND sibling.pid<=p.pid)
		+ CASE WHEN NULLIF(trim(v.season_id),'') IS NULL THEN 0 ELSE (
			SELECT count(*) FROM video earlier JOIN page part ON part.video_id=earlier.id
			WHERE earlier.source_id=s.id AND trim(earlier.season_id)=trim(v.season_id) AND earlier.deleted=0 AND earlier.valid=1
			AND (earlier.pubtime<v.pubtime OR (earlier.pubtime=v.pubtime AND earlier.id<v.id))) END
		FROM page p JOIN video v ON v.id=p.video_id JOIN source s ON s.id=v.source_id AND s.kind='submission'
		LEFT JOIN biligo_submission_seasons grouping ON grouping.submission_id=s.id AND
			grouping.season_key=COALESCE(NULLIF(trim(v.season_id),''),'video:'||v.bvid)
		WHERE p.id=? AND (NULLIF(trim(v.season_id),'') IS NOT NULL OR (SELECT count(*) FROM page WHERE video_id=v.id)>1)`, page.ID).
		Scan(&result.SubmissionAuthor, &metaRaw, &result.SubmissionSeason, &result.SubmissionSeasonTitle,
			&result.SubmissionCover, &result.SubmissionEpisode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	meta := decodeSourceMeta(metaRaw)
	if meta.UpperID != nil {
		result.SubmissionMID = *meta.UpperID
	}
	result.SubmissionGroup = true
	return nil
}

func namingTime(value string, zone *time.Location) time.Time {
	unix, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		unix = catalogTimestamp(value)
	}
	if unix <= 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0).In(zone)
}
