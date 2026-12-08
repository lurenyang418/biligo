package database

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"biligo/internal/bilibili"
)

const mediaMetadataVersion = "media-metadata-v1"
const chapterCatalogVersion = "chapter-catalog-v1"
const chapterSeasonVersion = "chapter-season-v1"
const catalogVersion = "catalog-v1"
const submissionCatalogVersion = "submission-catalog-v1"
const collectionCatalogVersion = "collection-catalog-v1"
const watchLaterCatalogVersion = "watch-later-catalog-v1"
const playStreamCacheVersion = "play-stream-cache-v1"
const videoSeasonVersion = "video-season-v1"
const videoEpisodeNumberVersion = "video-episode-number-v1"
const sourceSidecarsVersion = "source-sidecars-v1"
const (
	SyncFavoriteTask   = "sync_favorite"
	SyncSubmissionTask = "sync_submission"
	SyncCollectionTask = "sync_collection"
	SyncBangumiTask    = "sync_bangumi"
	SyncPugvTask       = "sync_pugv"
	SyncWatchLaterTask = "sync_watch_later"
)

type ScanSourceKind string

const (
	BangumiKind    ScanSourceKind = "bangumi"
	PugvKind       ScanSourceKind = "pugv"
	SubmissionKind ScanSourceKind = "submission"
	CollectionKind ScanSourceKind = "collection"
	FavoriteKind   ScanSourceKind = "favorite"
	WatchLaterKind ScanSourceKind = "watch_later"
)

func (k ScanSourceKind) Supported() bool {
	return k == FavoriteKind || k == WatchLaterKind || k == CollectionKind || k == SubmissionKind || k.EpisodeType() != 0
}

// table is a whitelist for SQL identifiers. Callers use the source kind
// constants or validate the request with Supported before accessing the DB.
func (k ScanSourceKind) table() string {
	switch k {
	case WatchLaterKind:
		return "watch_later"
	case CollectionKind:
		return "collection"
	case SubmissionKind:
		return "submission"
	case BangumiKind, PugvKind:
		return "video_source"
	default:
		return "favorite"
	}
}

func (k ScanSourceKind) EpisodeType() int {
	switch k {
	case BangumiKind:
		return 1
	case PugvKind:
		return 2
	default:
		return 0
	}
}

func (k ScanSourceKind) sourceScope() string {
	if episodeType := k.EpisodeType(); episodeType != 0 {
		return " AND type=" + strconv.Itoa(episodeType)
	}
	return ""
}

func (k ScanSourceKind) videoKey() string {
	return k.table() + "_id"
}

var (
	ErrCatalogReadOnly  = errors.New("旧数据库以只读模式打开，无法同步视频来源")
	ErrBangumiExists    = errors.New("该番剧季度来源已存在")
	ErrPugvExists       = errors.New("该课程已存在")
	ErrFavoriteExists   = errors.New("该收藏夹已存在")
	ErrSubmissionExists = errors.New("该 UP 主投稿来源已存在")
	ErrCollectionExists = errors.New("该合集或列表已存在")
	ErrWatchLaterExists = errors.New("稍后再看来源已存在")
)

//go:embed migrations/catalog_v1.sql
var catalogSchema string

//go:embed migrations/watch_later_catalog_v1.sql
var watchLaterCatalogSchema string

//go:embed migrations/collection_catalog_v1.sql
var collectionCatalogSchema string

//go:embed migrations/submission_catalog_v1.sql
var submissionCatalogSchema string

//go:embed migrations/chapter_catalog_v1.sql
var chapterCatalogSchema string

//go:embed migrations/media_metadata_v1.sql
var mediaMetadataSchema string

//go:embed migrations/play_stream_cache_v1.sql
var playStreamCacheSchema string

//go:embed migrations/scan_notification_v1.sql
var scanNotificationSchema string

func (db *DB) InitializeCatalog(ctx context.Context) error {
	if db.ReadOnly {
		return nil
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := applyCatalogMigration(ctx, tx, catalogVersion, catalogSchema); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, chapterCatalogVersion, chapterCatalogSchema); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, chapterSeasonVersion, "ALTER TABLE biligo_page_chapters ADD COLUMN series_dir TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, groupChaptersVersion, groupChaptersSchema); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, playStreamCacheVersion, playStreamCacheSchema); err != nil {
		return err
	}
	seasonColumn, err := videoSeasonColumn(ctx, tx)
	if err != nil {
		return err
	}
	if seasonColumn == "NULL" {
		if err := applyCatalogMigration(ctx, tx, videoSeasonVersion, "ALTER TABLE video ADD COLUMN season_id TEXT"); err != nil {
			return err
		}
	}
	hasEpisodeNumber, err := videoColumnExists(ctx, tx, "episode_number")
	if err != nil {
		return err
	}
	if !hasEpisodeNumber {
		if err := applyCatalogMigration(ctx, tx, videoEpisodeNumberVersion, "ALTER TABLE video ADD COLUMN episode_number INTEGER"); err != nil {
			return err
		}
	}

	if err := applyCatalogMigration(ctx, tx, scanNotificationVersion, scanNotificationSchema); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, scanStrategyVersion, scanStrategySchema); err != nil {
		return err
	}
	if err := applyCatalogMigration(ctx, tx, submissionSeasonsVersion, submissionSeasonsSchema); err != nil {
		return err
	}
	if err := ensureSourceSidecarColumns(ctx, tx); err != nil {
		return err
	}
	if !db.LegacyCatalog {
		if err := applyCatalogMigration(ctx, tx, mediaMetadataVersion, mediaMetadataSchema); err != nil {
			return err
		}
		if err := applyCatalogMigration(ctx, tx, submissionCatalogVersion, submissionCatalogSchema); err != nil {
			return err
		}
		if err := applyCatalogMigration(ctx, tx, collectionCatalogVersion, collectionCatalogSchema); err != nil {
			return err
		}
		if err := applyCatalogMigration(ctx, tx, watchLaterCatalogVersion, watchLaterCatalogSchema); err != nil {
			return err
		}
	}
	if err := repairCompletedVideoStatus(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func repairCompletedVideoStatus(ctx context.Context, tx *sql.Tx) error {
	completed := videoAllSlotsMask | statusComplete
	_, err := tx.ExecContext(ctx, `UPDATE video SET download_status=?
		WHERE download_status=? AND EXISTS (SELECT 1 FROM page p WHERE p.video_id=video.id)
		AND NOT EXISTS (SELECT 1 FROM page p WHERE p.video_id=video.id AND (p.download_status & 511)<>511)`,
		completed, videoPageStatusMask)
	return err
}

func applyCatalogMigration(ctx context.Context, tx *sql.Tx, version, schema string) error {
	result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO biligo_schema_migrations(version) VALUES (?)", version)
	if err != nil {
		return err
	}
	created, err := result.RowsAffected()
	if err != nil || created == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, schema)
	return err
}

func tableColumnExists(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info('"+table+"') WHERE name=?)", column).Scan(&exists)
	return exists, err
}

func ensureSourceSidecarColumns(ctx context.Context, tx *sql.Tx) error {
	result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO biligo_schema_migrations(version) VALUES (?)", sourceSidecarsVersion)
	if err != nil {
		return err
	}
	created, err := result.RowsAffected()
	if err != nil || created == 0 {
		return err
	}
	for _, table := range []string{"favorite", "collection", "submission", "watch_later", "video_source"} {
		for _, column := range []string{"download_cover", "download_nfo"} {
			exists, err := tableColumnExists(ctx, tx, table, column)
			if err != nil {
				return err
			}
			if !exists {
				if _, err := tx.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column+" BOOLEAN NOT NULL DEFAULT 1"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type FavoriteOptions struct {
	FavoritePolicy
	Filter           json.RawMessage `json:"filter_option"`
	Keywords         []string        `json:"keyword_filters"`
	KeywordMode      *string         `json:"keyword_filter_mode"`
	AudioOnly        bool            `json:"audio_only"`
	AudioOnlyM4AOnly bool            `json:"audio_only_m4a_only"`
	FlatFolder       bool            `json:"flat_folder"`
	SplitChapters    bool            `json:"split_chapters_after_download"`
	Charge           *bool           `json:"download_charge_videos"`
	Cover            *bool           `json:"download_cover"`
	NFO              *bool           `json:"download_nfo"`
	Danmaku          *bool           `json:"download_danmaku"`
	Subtitle         *bool           `json:"download_subtitle"`
	AISubtitle       *bool           `json:"download_ai_subtitle"`
	SubtitleLanguage string          `json:"ai_subtitle_language"`
	AIRename         bool            `json:"ai_rename"`
	VideoPrompt      string          `json:"ai_rename_video_prompt"`
	AudioPrompt      string          `json:"ai_rename_audio_prompt"`
	RenameMultiPage  bool            `json:"ai_rename_enable_multi_page"`
	RenameCollection bool            `json:"ai_rename_enable_collection"`
	RenameBangumi    bool            `json:"ai_rename_enable_bangumi"`
	RenameParent     bool            `json:"ai_rename_rename_parent_dir"`
}

type ScanSource struct {
	ID         int32
	FID        int64
	Enabled    bool
	Collection bilibili.CollectionRef
	Submission SubmissionSource
}

type CollectionOptions struct {
	Ref       bilibili.CollectionRef
	Cover     *string
	Aggregate bool
}

type SubmissionOptions struct {
	UID        int64
	Selected   []string
	UseDynamic bool
}

type SubmissionSource struct {
	UID        int64
	Selected   map[string]bool
	CreatedAt  int64
	UseDynamic bool
}

func (db *DB) CreateSubmission(ctx context.Context, name, path string, submission SubmissionOptions, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, SubmissionKind, 0, name, path, options, CollectionOptions{}, submission, EpisodeSourceOptions{})
}

func (db *DB) CreateCollection(ctx context.Context, name, path string, collection CollectionOptions, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, CollectionKind, 0, name, path, options, collection, SubmissionOptions{}, EpisodeSourceOptions{})
}

func (db *DB) CreateFavorite(ctx context.Context, fid int64, name, path string, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, FavoriteKind, fid, name, path, options, CollectionOptions{}, SubmissionOptions{}, EpisodeSourceOptions{})
}

func (db *DB) CreateWatchLater(ctx context.Context, path string, options FavoriteOptions) (int32, error) {
	return db.createScanSource(ctx, WatchLaterKind, 0, "", path, options, CollectionOptions{}, SubmissionOptions{}, EpisodeSourceOptions{})
}

func (db *DB) createScanSource(ctx context.Context, kind ScanSourceKind, fid int64, name, path string, options FavoriteOptions, collection CollectionOptions, submission SubmissionOptions, episode EpisodeSourceOptions) (int32, error) {
	if db.ReadOnly {
		return 0, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var keywords any
	if len(options.Keywords) != 0 {
		raw, _ := json.Marshal(options.Keywords)
		keywords = string(raw)
	}
	var filter any
	if len(options.Filter) != 0 && string(options.Filter) != "null" {
		filter = string(options.Filter)
	}
	language := options.SubtitleLanguage
	if language == "" {
		language = "zh-CN"
	}
	prefix, values, suffix := "f_id,name,", "VALUES(?,?,", ") ON CONFLICT(f_id) DO NOTHING"
	args := []any{fid, name}
	duplicate := ErrFavoriteExists
	var suffixArgs []any
	switch kind {
	case WatchLaterKind:
		prefix, values, suffix = "", "SELECT ", " WHERE NOT EXISTS(SELECT 1 FROM watch_later)"
		args = nil
		duplicate = ErrWatchLaterExists
	case CollectionKind:
		prefix, values = "s_id,m_id,type,name,cover,aggregate_enabled,episode_order_strategy,", "SELECT ?,?,?,?,?,?,1,"
		suffix = " WHERE NOT EXISTS(SELECT 1 FROM collection WHERE s_id=? AND m_id=? AND type=?)"
		args = []any{collection.Ref.SID, collection.Ref.MID, collection.Ref.Type, name, collection.Cover, collection.Aggregate}
		suffixArgs = []any{collection.Ref.SID, collection.Ref.MID, collection.Ref.Type}
		duplicate = ErrCollectionExists
	case SubmissionKind:
		var selected any
		if submission.Selected != nil {
			raw, _ := json.Marshal(submission.Selected)
			selected = string(raw)
		}
		prefix, values = "upper_id,upper_name,selected_videos,use_dynamic_api,", "SELECT ?,?,?,?,"
		suffix = " WHERE NOT EXISTS(SELECT 1 FROM submission WHERE upper_id=?)"
		args = []any{submission.UID, name, selected, submission.UseDynamic}
		suffixArgs = []any{submission.UID}
		duplicate = ErrSubmissionExists
	case BangumiKind:
		prefix, values = "name,type,season_id,media_id,download_all_seasons,selected_seasons,", "SELECT ?,1,?,?,?,?,"
		suffix = " WHERE NOT EXISTS(SELECT 1 FROM video_source WHERE type=1 AND season_id=?)"
		args = []any{name, episode.SeasonID, episode.MediaID, episode.All, encodedSeasons(episode.Selected)}
		suffixArgs = []any{episode.SeasonID}
		duplicate = ErrBangumiExists
	case PugvKind:
		prefix, values = "name,type,season_id,ep_id,", "SELECT ?,2,?,?,"
		suffix = " WHERE NOT EXISTS(SELECT 1 FROM video_source WHERE type=2 AND season_id=?)"
		args = []any{name, episode.SeasonID, episode.EpisodeID}
		suffixArgs = []any{episode.SeasonID}
		duplicate = ErrPugvExists
	}
	created := timeField(time.Now().Unix())
	if db.LegacyCatalog {
		created = legacyTimestamp(time.Now().Unix())
	}
	args = append(args, path, created, filter, keywords, options.KeywordMode,
		options.AudioOnly, options.AudioOnlyM4AOnly, options.FlatFolder, options.SplitChapters, options.Charge,
		options.Cover, options.NFO, options.Danmaku,
		options.Subtitle, options.AISubtitle, language, options.AIRename, options.VideoPrompt, options.AudioPrompt,
		options.RenameMultiPage, options.RenameCollection, options.RenameBangumi, options.RenameParent)
	args = append(args, suffixArgs...)
	var id int32
	err = tx.QueryRowContext(ctx, `INSERT INTO `+kind.table()+`(`+prefix+`path,created_at,latest_row_at,scan_deleted_videos,enabled,filter_option,keyword_filters,keyword_filter_mode,
        audio_only,audio_only_m4a_only,flat_folder,split_chapters_after_download,download_charge_videos,download_cover,download_nfo,download_danmaku,
        download_subtitle,download_ai_subtitle,ai_subtitle_language,ai_rename,ai_rename_video_prompt,ai_rename_audio_prompt,
        ai_rename_enable_multi_page,ai_rename_enable_collection,ai_rename_enable_bangumi,ai_rename_rename_parent_dir)
        `+values+`?,?,'',0,1,?,?,?,?,?,?,?,COALESCE(?,1),COALESCE(?,1),COALESCE(?,1),COALESCE(?,1),COALESCE(?,1),COALESCE(?,1),?,?,?,?,?,?,?,?`+suffix+" RETURNING id",
		args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, duplicate
	}
	if err != nil {
		return 0, err
	}
	if options.Blacklist != nil || options.Whitelist != nil || options.MinDuration != nil || options.MaxDuration != nil || options.PublishedAfter != nil || options.PublishedBefore != nil {
		if err := writeSourcePolicy(ctx, tx, kind, id, options.FavoritePolicy); err != nil {
			return 0, err
		}
	}

	if err := enqueueSingleScan(ctx, tx, kind, id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

type ScanSourcePayload struct {
	SourceID int32 `json:"source_id"`
}

func scanSourceSpec(kind ScanSourceKind, id int32) TaskSpec {
	payload, _ := json.Marshal(ScanSourcePayload{SourceID: id})
	taskType := SyncFavoriteTask
	switch kind {
	case WatchLaterKind:
		taskType = SyncWatchLaterTask
	case CollectionKind:
		taskType = SyncCollectionTask
	case SubmissionKind:
		taskType = SyncSubmissionTask
	case BangumiKind:
		taskType = SyncBangumiTask
	case PugvKind:
		taskType = SyncPugvTask
	}
	return TaskSpec{Type: taskType, DedupeKey: strconv.FormatInt(int64(id), 10), Payload: payload}
}

func (db *DB) ScanSource(ctx context.Context, kind ScanSourceKind, id int32) (ScanSource, error) {
	var source ScanSource
	if kind == SubmissionKind {
		var raw []byte
		var created string
		err := db.SQL.QueryRowContext(ctx, "SELECT id,enabled,upper_id,selected_videos,created_at,use_dynamic_api FROM submission WHERE id=?", id).
			Scan(&source.ID, &source.Enabled, &source.Submission.UID, &raw, &created, &source.Submission.UseDynamic)
		if err != nil {
			return source, err
		}
		if len(raw) != 0 {
			var selected []string
			if err := json.Unmarshal(raw, &selected); err != nil {
				return source, err
			}
			if selected != nil {
				source.Submission.Selected = make(map[string]bool, len(selected))
				for _, bvid := range selected {
					source.Submission.Selected[bvid] = true
				}
				source.Submission.CreatedAt = catalogTimestamp(created, db.LegacyCatalog)
			}
		}
		return source, nil
	}
	columns := "f_id,0,0,0"
	switch kind {
	case WatchLaterKind:
		columns = "0,0,0,0"
	case CollectionKind:
		columns = "0,m_id,s_id,type"
	}
	err := db.SQL.QueryRowContext(ctx, "SELECT id,enabled,"+columns+" FROM "+kind.table()+" WHERE id=?", id).
		Scan(&source.ID, &source.Enabled, &source.FID, &source.Collection.MID, &source.Collection.SID, &source.Collection.Type)
	return source, err
}

func (db *DB) SyncedSourceVideos(ctx context.Context, kind ScanSourceKind, id int32) (map[string]int64, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT bvid,CASE WHEN typeof(favtime)='integer' THEN favtime ELSE COALESCE(CAST(strftime('%s',favtime,'-8 hours') AS INTEGER),0) END FROM video
		WHERE `+kind.videoKey()+`=? AND EXISTS(SELECT 1 FROM page WHERE page.video_id=video.id)
		AND (video.deleted=0 OR NOT `+sourceRestoresDeleted(kind)+`)`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int64)
	for rows.Next() {
		var bvid string
		var modified int64
		if err := rows.Scan(&bvid, &modified); err != nil {
			return nil, err
		}
		result[bvid] = modified
	}
	return result, rows.Err()
}

func timeField(value int64) string {
	if value <= 0 {
		return ""
	}
	return time.Unix(value, 0).UTC().Format(time.DateTime)
}

// Native databases store naive timestamps in UTC; hei uses Beijing time.
func catalogTimestamp(value string, legacy bool) int64 {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.Unix()
	}
	if parsed, err := time.Parse(time.DateTime+" -07:00", value); err == nil {
		return parsed.Unix()
	}
	zone := time.UTC
	if legacy {
		zone = time.FixedZone("UTC+8", 8*60*60)
	}
	if parsed, err := time.ParseInLocation(time.DateTime, value, zone); err == nil {
		return parsed.Unix()
	}
	return 0
}

func legacyTimestamp(value int64) string {
	if value <= 0 {
		return "1970-01-01 00:00:00"
	}
	return time.Unix(value, 0).In(time.FixedZone("UTC+8", 8*60*60)).Format(time.DateTime)
}

const heiVideoIdentity = `ifnull(collection_id,-1), ifnull(favorite_id,-1), ifnull(watch_later_id,-1),
	ifnull(submission_id,-1), ifnull(source_id,-1), bvid, ifnull(ep_id,'')`

const heiUpsertVideo = `INSERT INTO video(bvid,name,upper_name,upper_id,upper_face,category,intro,path,cover,ctime,pubtime,
	favtime,favorite_id,is_charge_video,valid,download_status)
	VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,0)
	ON CONFLICT(` + heiVideoIdentity + `) DO UPDATE SET name=excluded.name,upper_name=excluded.upper_name,cover=excluded.cover,
	intro=excluded.intro,pubtime=excluded.pubtime,favtime=excluded.favtime,is_charge_video=excluded.is_charge_video RETURNING id`

func (db *DB) SaveSourceVideo(ctx context.Context, job Task, kind ScanSourceKind, source ScanSource, item bilibili.FavoriteVideo, video bilibili.Video, pages []bilibili.Page) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	var videoID int64
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM video WHERE "+kind.videoKey()+"=? AND bvid=?)", source.ID, video.BVID).Scan(&exists); err != nil {
		return err
	}

	var row *sql.Row
	if db.LegacyCatalog {
		query := strings.Replace(heiUpsertVideo, "favtime,favorite_id,", "favtime,"+kind.videoKey()+",", 1)
		row = tx.QueryRowContext(ctx, query,
			video.BVID, video.Title, video.Owner.Name, video.Owner.ID, video.Owner.Face, video.Category, video.Description, "", video.Cover,
			legacyTimestamp(video.CreatedAt), legacyTimestamp(video.PublishedAt), legacyTimestamp(item.FavoritedAt), source.ID, video.Charge)
	} else {
		row = tx.QueryRowContext(ctx, `INSERT INTO video(bvid,name,upper_name,path,cover,intro,pubtime,favtime,`+kind.videoKey()+`,is_charge_video)
			VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(`+kind.videoKey()+`,bvid) DO UPDATE SET name=excluded.name,upper_name=excluded.upper_name,cover=excluded.cover,
				intro=excluded.intro,pubtime=excluded.pubtime,favtime=excluded.favtime,is_charge_video=excluded.is_charge_video RETURNING id`,
			video.BVID, video.Title, video.Owner.Name, "", video.Cover, video.Description, timeField(video.PublishedAt), item.FavoritedAt, source.ID, video.Charge)
	}
	if err := row.Scan(&videoID); err != nil {
		return err
	}
	if kind == SubmissionKind {
		if err := recordSubmissionMembership(ctx, tx, source, videoID, item, video); err != nil {
			return err
		}
	}
	if err := db.restoreListedVideo(ctx, tx, kind, source.ID, videoID); err != nil {
		return err
	}
	var stillDeleted bool
	if err := tx.QueryRowContext(ctx, "SELECT deleted FROM video WHERE id=?", videoID).Scan(&stillDeleted); err != nil {
		return err
	}
	if stillDeleted {
		return tx.Commit()
	}
	if !exists {
		if err := recordScanDiscovery(ctx, tx, job.ID, videoID); err != nil {
			return err
		}
		if kind.usesScanStrategy() {
			if _, err := tx.ExecContext(ctx, "UPDATE task_queue SET task_data=json_set(task_data,'$.discovered_video',1) WHERE public_id=?", job.ID); err != nil {
				return err
			}
		}
	}
	for _, page := range pages {
		columns, values := "video_id,pid,cid,name,height,image,duration", "?,?,?,?,?,?,?"
		args := []any{videoID, page.Index, page.CID, page.Name, page.Dimension.Height, page.Image, page.Duration}
		if db.LegacyCatalog {
			columns += ",width,download_status"
			values += ",?,0"
			args = append(args, page.Dimension.Width)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO page(`+columns+`) VALUES(`+values+`)
			ON CONFLICT(video_id,pid) DO UPDATE SET name=CASE WHEN EXISTS(SELECT 1 FROM biligo_page_chapters WHERE page_id=page.id) THEN page.name ELSE excluded.name END,
			cid=CASE WHEN page.path IS NOT NULL THEN page.cid ELSE excluded.cid END,
			height=CASE WHEN page.path IS NOT NULL THEN page.height ELSE excluded.height END,
            duration=CASE WHEN page.path IS NOT NULL THEN page.duration ELSE excluded.duration END,
			image=CASE WHEN page.path IS NOT NULL THEN page.image ELSE excluded.image END`, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) FinishSourceScan(ctx context.Context, job Task, kind ScanSourceKind, id int32, latest int64) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	if latest > 0 {
		date := timeField(latest)
		if db.LegacyCatalog {
			date = legacyTimestamp(latest)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET latest_row_at=max(latest_row_at,?) WHERE id=?"+kind.sourceScope(), date, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET scan_deleted_videos_once=0 WHERE id=?"+
		kind.sourceScope()+" AND enabled=1 AND scan_deleted_videos_once=1 AND NOT ("+pauseSQL+")", id); err != nil {
		return err
	}
	if kind == SubmissionKind {
		if _, err := tx.ExecContext(ctx, "UPDATE task_queue SET task_data=json_remove(task_data,'$.submission_checkpoint') WHERE public_id=?", job.ID); err != nil {
			return err
		}
	}
	if kind.usesScanStrategy() {
		if err := recordScanCompletion(ctx, tx, kind, id, job); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func fenceCatalogWrite(ctx context.Context, tx *sql.Tx, job Task) error {
	// The first statement acquires the SQLite write lock and validates the lease.
	return requireOwned(tx.ExecContext(ctx, `UPDATE task_queue SET updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND lease_token=? AND status='processing' AND cancel_requested=0 AND lease_until>?`,
		job.ID, job.Lease, time.Now().UnixMilli()))
}
