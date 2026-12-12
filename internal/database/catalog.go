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

// Historical migration version constants kept so db.Open and restore validation
// recognize databases created by earlier biligo releases.
const (
	mediaMetadataVersion      = "media-metadata-v1"
	chapterCatalogVersion     = "chapter-catalog-v1"
	chapterSeasonVersion      = "chapter-season-v1"
	groupChaptersVersion      = "group-chapters-v1"
	catalogVersion            = "catalog-v1"
	submissionCatalogVersion  = "submission-catalog-v1"
	collectionCatalogVersion  = "collection-catalog-v1"
	watchLaterCatalogVersion  = "watch-later-catalog-v1"
	playStreamCacheVersion    = "play-stream-cache-v1"
	videoSeasonVersion        = "video-season-v1"
	videoEpisodeNumberVersion = "video-episode-number-v1"
	sourceSidecarsVersion     = "source-sidecars-v1"
	submissionSeasonsVersion  = "submission-seasons-v1"
)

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

var (
	ErrCatalogReadOnly  = errors.New("数据库以只读模式打开，无法修改视频来源")
	ErrBangumiExists    = errors.New("该番剧季度来源已存在")
	ErrPugvExists       = errors.New("该课程已存在")
	ErrFavoriteExists   = errors.New("该收藏夹已存在")
	ErrSubmissionExists = errors.New("该 UP 主投稿来源已存在")
	ErrCollectionExists = errors.New("该合集或列表已存在")
	ErrWatchLaterExists = errors.New("稍后再看来源已存在")
)

//go:embed migrations/schema_v2.sql
var schemaV2SQL string

//go:embed migrations/scan_notification_v1.sql
var scanNotificationSchema string

func (db *DB) InitializeCatalog(ctx context.Context) error {
	if db.ReadOnly {
		return nil
	}
	// Check whether this database is already on schema-v2, needs v1->v2 migration,
	// or is a fresh database.
	var hasV2 bool
	if err := db.SQL.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM biligo_schema_migrations WHERE version=?)`, schemaV2Version).Scan(&hasV2); err != nil {
		return err
	}
	if !hasV2 {
		hasV1, err := db.HasTable(ctx, "favorite")
		if err != nil {
			return err
		}
		if hasV1 {
			if err := db.migrateV1ToV2(ctx); err != nil {
				return err
			}
		} else {
			tx, err := db.SQL.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if err := applyCatalogMigration(ctx, tx, schemaV2Version, schemaV2SQL); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
		}
	}

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := applyCatalogMigration(ctx, tx, scanNotificationVersion, scanNotificationSchema); err != nil {
		return err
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

type FavoriteOptions struct {
	FavoritePolicy
	Filter           json.RawMessage `json:"filter_option"`
	Keywords         []string        `json:"keyword_filters"`
	KeywordMode      *string         `json:"keyword_filter_mode"`
	AudioOnly        bool            `json:"audio_only"`
	AudioOnlyM4AOnly bool            `json:"audio_only_m4a_only"`
	FlatFolder       bool            `json:"flat_folder"`
	Charge           *bool           `json:"download_charge_videos"`
	Cover            *bool           `json:"download_cover"`
	NFO              *bool           `json:"download_nfo"`
	Danmaku          *bool           `json:"download_danmaku"`
	Subtitle         *bool           `json:"download_subtitle"`
	AISubtitle       *bool           `json:"download_ai_subtitle"`
	SubtitleLanguage string          `json:"ai_subtitle_language"`
}

type ScanSource struct {
	ID         int32
	FID        int64
	Enabled    bool
	Collection bilibili.CollectionRef
	Submission SubmissionSource
}

type CollectionOptions struct {
	Ref   bilibili.CollectionRef
	Cover *string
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
	return db.createScanSource(ctx, WatchLaterKind, 0, "稍后再看", path, options, CollectionOptions{}, SubmissionOptions{}, EpisodeSourceOptions{})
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

	var filter any
	if len(options.Filter) != 0 && string(options.Filter) != "null" {
		filter = string(options.Filter)
	}
	language := strings.TrimSpace(options.SubtitleLanguage)
	if language == "" {
		language = "zh-CN"
	}

	var meta sourceMeta
	duplicate := ErrFavoriteExists
	switch kind {
	case FavoriteKind:
		f := fid
		meta.FID = &f
		duplicate = ErrFavoriteExists
	case WatchLaterKind:
		if name == "" {
			name = "稍后再看"
		}
		duplicate = ErrWatchLaterExists
	case CollectionKind:
		s, m, ct := collection.Ref.SID, collection.Ref.MID, int32(collection.Ref.Type)
		meta.SID, meta.MID, meta.CollectionType, meta.Cover = &s, &m, &ct, collection.Cover
		duplicate = ErrCollectionExists
	case SubmissionKind:
		u, d := submission.UID, submission.UseDynamic
		meta.UpperID, meta.UseDynamicAPI, meta.SelectedVideos = &u, &d, submission.Selected
		duplicate = ErrSubmissionExists
	case BangumiKind:
		s, all := episode.SeasonID, episode.All
		meta.SeasonID, meta.MediaID, meta.DownloadAllSeasons, meta.SelectedSeasons = &s, episode.MediaID, &all, episode.Selected
		duplicate = ErrBangumiExists
	case PugvKind:
		s := episode.SeasonID
		meta.SeasonID, meta.EpisodeID = &s, episode.EpisodeID
		duplicate = ErrPugvExists
	}

	// Fold legacy Keywords/KeywordMode into Blacklist/Whitelist if caller passed them.
	policy := options.FavoritePolicy
	if policy.Blacklist == nil && policy.Whitelist == nil && len(options.Keywords) != 0 {
		policy.CaseSensitive = true
		if options.KeywordMode != nil && *options.KeywordMode == "whitelist" {
			policy.Whitelist = options.Keywords
			policy.Blacklist = []string{}
		} else {
			policy.Blacklist = options.Keywords
			policy.Whitelist = []string{}
		}
	}

	created := timeField(time.Now().Unix())
	extKey := sourceExternalKey(kind, meta)
	var id int32
	err = tx.QueryRowContext(ctx, `INSERT INTO source(
		kind, external_key, name, path, created_at, latest_row_at, scan_deleted_videos, enabled,
		filter_option, audio_only, audio_only_m4a_only, flat_folder,
		download_charge_videos, download_cover, download_nfo, download_danmaku,
		download_subtitle, download_ai_subtitle, ai_subtitle_language, meta_json
	) VALUES(?,?,?,?,?,'',0,1,?,?,?,?,COALESCE(?,0),COALESCE(?,1),COALESCE(?,1),COALESCE(?,0),COALESCE(?,0),COALESCE(?,0),?,?)
	ON CONFLICT(kind, external_key) DO NOTHING RETURNING id`,
		string(kind), extKey, name, path, created, filter,
		options.AudioOnly, options.AudioOnlyM4AOnly, options.FlatFolder,
		options.Charge, options.Cover, options.NFO, options.Danmaku,
		options.Subtitle, options.AISubtitle, language, encodeSourceMeta(meta),
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, duplicate
	}
	if err != nil {
		return 0, err
	}
	if policy.Blacklist != nil || policy.Whitelist != nil || policy.MinDuration != nil || policy.MaxDuration != nil || policy.PublishedAfter != nil || policy.PublishedBefore != nil {
		if err := writeSourcePolicy(ctx, tx, kind, id, policy); err != nil {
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
	var created string
	var metaRaw []byte
	err := db.SQL.QueryRowContext(ctx, `SELECT id, enabled, created_at, meta_json FROM source WHERE id=? AND kind=?`, id, string(kind)).
		Scan(&source.ID, &source.Enabled, &created, &metaRaw)
	if err != nil {
		return source, err
	}
	meta := decodeSourceMeta(metaRaw)
	switch kind {
	case FavoriteKind:
		if meta.FID != nil {
			source.FID = *meta.FID
		}
	case CollectionKind:
		if meta.MID != nil {
			source.Collection.MID = *meta.MID
		}
		if meta.SID != nil {
			source.Collection.SID = *meta.SID
		}
		if meta.CollectionType != nil {
			source.Collection.Type = bilibili.CollectionType(*meta.CollectionType)
		}
	case SubmissionKind:
		if meta.UpperID != nil {
			source.Submission.UID = *meta.UpperID
		}
		if meta.UseDynamicAPI != nil {
			source.Submission.UseDynamic = *meta.UseDynamicAPI
		}
		if meta.SelectedVideos != nil {
			source.Submission.Selected = make(map[string]bool, len(meta.SelectedVideos))
			for _, bvid := range meta.SelectedVideos {
				source.Submission.Selected[bvid] = true
			}
			source.Submission.CreatedAt = catalogTimestamp(created)
		}
	}
	return source, nil
}

func (db *DB) SyncedSourceVideos(ctx context.Context, kind ScanSourceKind, id int32) (map[string]int64, error) {
	rows, err := db.SQL.QueryContext(ctx, `SELECT bvid, favtime FROM video
		WHERE source_id=? AND EXISTS(SELECT 1 FROM page WHERE page.video_id=video.id)
		AND (video.deleted=0 OR NOT `+sourceRestoresDeleted()+`)`, id, id, string(kind))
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

func catalogTimestamp(value string) int64 {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.Unix()
	}
	if parsed, err := time.Parse(time.DateTime+" -07:00", value); err == nil {
		return parsed.Unix()
	}
	if parsed, err := time.ParseInLocation(time.DateTime, value, time.UTC); err == nil {
		return parsed.Unix()
	}
	return 0
}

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
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM video WHERE source_id=? AND bvid=? AND ep_id='')", source.ID, video.BVID).Scan(&exists); err != nil {
		return err
	}

	err = tx.QueryRowContext(ctx, `INSERT INTO video(source_id,bvid,ep_id,name,upper_name,path,cover,intro,pubtime,favtime,is_charge_video)
		VALUES(?,?,'',?,?,?,?,?,?,?,?)
		ON CONFLICT(source_id,bvid,ep_id) DO UPDATE SET name=excluded.name,upper_name=excluded.upper_name,cover=excluded.cover,
			intro=excluded.intro,pubtime=excluded.pubtime,favtime=excluded.favtime,is_charge_video=excluded.is_charge_video RETURNING id`,
		source.ID, video.BVID, video.Title, video.Owner.Name, "", video.Cover, video.Description, timeField(video.PublishedAt), item.FavoritedAt, video.Charge).Scan(&videoID)
	if err != nil {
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO page(video_id,pid,cid,name,height,image,duration) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(video_id,pid) DO UPDATE SET name=excluded.name,
			cid=CASE WHEN page.path IS NOT NULL THEN page.cid ELSE excluded.cid END,
			height=CASE WHEN page.path IS NOT NULL THEN page.height ELSE excluded.height END,
			duration=CASE WHEN page.path IS NOT NULL THEN page.duration ELSE excluded.duration END,
			image=CASE WHEN page.path IS NOT NULL THEN page.image ELSE excluded.image END`,
			videoID, page.Index, page.CID, page.Name, page.Dimension.Height, page.Image, page.Duration); err != nil {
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
		if _, err := tx.ExecContext(ctx, "UPDATE source SET latest_row_at=max(latest_row_at,?) WHERE id=? AND kind=?", date, id, string(kind)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE source SET scan_deleted_videos_once=0 WHERE id=? AND kind=? AND enabled=1 AND scan_deleted_videos_once=1 AND NOT ("+pauseSQL+")", id, string(kind)); err != nil {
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
