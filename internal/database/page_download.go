package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"time"
)

const DownloadFavoritePageTask = "download_favorite_page"

const (
	pageMediaStatusMask uint32 = 7 << 3
	videoAllSlotsMask   uint32 = 0x7fff
	videoCoverSlotMask  uint32 = 7
	videoInfoSlotMask   uint32 = 7 << 3
	videoAuthorSlots    uint32 = (7 << 6) | (7 << 9)
)

var ErrDownloadUnavailable = errors.New("此分 P 目前无法下载")

type DownloadPagePayload struct {
	PageID int32 `json:"page_id"`
}

type DownloadPage struct {
	ID                                                       int32
	PID                                                      int
	CID                                                      int64
	VideoID                                                  int32
	SubmissionID                                             int32
	CollectionID                                             int32
	CollectionSeason                                         int
	CollectionAggregate                                      bool
	EpisodeType                                              int
	BVID, Title, Folder, EpisodeID                           string
	Path                                                     *string
	Status                                                   uint32
	AudioOnly, M4AOnly, Flat, Enabled, Charge, ChargeAllowed bool
	Filter                                                   *StreamFilter
	DownloadCover, DownloadNFO                               bool
	DownloadDanmaku, DownloadSubtitle, DownloadAISubtitle    bool
	AISubtitleLanguage                                       string
	SplitChapters                                            bool
	SourceSplitsChapters                                     bool
	ChapterStartMS, ChapterEndMS                             int64
	ChapterSeriesDir                                         string
	ChapterFirstEpisode                                      int
	GroupChapterKey                                          string
}

func (db *DB) DownloadPage(ctx context.Context, id int32) (DownloadPage, error) {
	return readDownloadPage(ctx, db.SQL, id)
}

func readDownloadPage(ctx context.Context, reader taskQueryer, id int32) (DownloadPage, error) {
	var page DownloadPage
	var filter, globalFilter []byte
	var singlePage bool
	err := reader.QueryRowContext(ctx, `SELECT p.id,p.pid,p.cid,v.id,v.bvid,v.name,CASE WHEN e.id IS NOT NULL THEN COALESCE(v.ep_id,'') ELSE '' END,COALESCE(e.type,0),COALESCE(e.path,c.path,f.path,s.path,w.path),p.path,p.download_status,
        COALESCE(e.audio_only,c.audio_only,f.audio_only,s.audio_only,w.audio_only),
        COALESCE(e.audio_only_m4a_only,c.audio_only_m4a_only,f.audio_only_m4a_only,s.audio_only_m4a_only,w.audio_only_m4a_only),COALESCE(e.flat_folder,c.flat_folder,f.flat_folder,s.flat_folder,w.flat_folder),COALESCE(e.enabled,c.enabled,f.enabled,s.enabled,w.enabled),
        v.is_charge_video,COALESCE(e.download_charge_videos,c.download_charge_videos,f.download_charge_videos,s.download_charge_videos,w.download_charge_videos),
        CASE WHEN e.id IS NOT NULL THEN e.filter_option WHEN c.id IS NOT NULL THEN c.filter_option WHEN f.id IS NOT NULL THEN f.filter_option WHEN s.id IS NOT NULL THEN s.filter_option ELSE w.filter_option END,
        (SELECT value_json FROM config_items WHERE key_name='filter_option'),
        COALESCE(e.download_cover,c.download_cover,f.download_cover,s.download_cover,w.download_cover,1),
        COALESCE(e.download_nfo,c.download_nfo,f.download_nfo,s.download_nfo,w.download_nfo,1),
        COALESCE(e.download_danmaku,c.download_danmaku,f.download_danmaku,s.download_danmaku,w.download_danmaku),
        COALESCE(e.download_subtitle,c.download_subtitle,f.download_subtitle,s.download_subtitle,w.download_subtitle),
        COALESCE(e.download_ai_subtitle,c.download_ai_subtitle,f.download_ai_subtitle,s.download_ai_subtitle,w.download_ai_subtitle),
        COALESCE(e.ai_subtitle_language,c.ai_subtitle_language,f.ai_subtitle_language,s.ai_subtitle_language,w.ai_subtitle_language),
        COALESCE(e.split_chapters_after_download,c.split_chapters_after_download,f.split_chapters_after_download,s.split_chapters_after_download,w.split_chapters_after_download),
        (SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id)=1,
        COALESCE(ch.start_ms,0),COALESCE(ch.end_ms,0),COALESCE(ch.series_dir,''),COALESCE(c.id,0),
		COALESCE(c.aggregate_season_number,0),COALESCE(c.aggregate_enabled=1 AND e.id IS NULL,0),
		CASE WHEN e.id IS NULL AND c.id IS NULL AND f.id IS NULL THEN COALESCE(s.id,0) ELSE 0 END,COALESCE(plan.first_episode,0),
		CASE WHEN e.id IS NULL AND c.aggregate_enabled=1 THEN 'c:'||c.id
			WHEN e.id IS NULL AND c.id IS NULL AND f.id IS NULL AND s.id IS NOT NULL AND NULLIF(trim(v.season_id),'') IS NOT NULL
			THEN 's:'||s.id||':'||trim(v.season_id) ELSE '' END
        FROM page p JOIN video v ON v.id=p.video_id
        LEFT JOIN biligo_page_chapters ch ON ch.page_id=p.id
		LEFT JOIN biligo_group_chapter_plan plan ON plan.page_id=ch.source_page_id
        LEFT JOIN video_source e ON e.id=v.source_id AND e.type=v.source_type AND e.type IN (1,2) AND v.ep_id IS NOT NULL AND v.ep_id<>''
        LEFT JOIN collection c ON c.id=v.collection_id
        LEFT JOIN favorite f ON f.id=v.favorite_id
        LEFT JOIN submission s ON s.id=v.submission_id
        LEFT JOIN watch_later w ON w.id=v.watch_later_id
        WHERE p.id=? AND v.deleted=0 AND v.valid=1 AND (e.id IS NOT NULL OR c.id IS NOT NULL OR f.id IS NOT NULL OR s.id IS NOT NULL OR w.id IS NOT NULL)`, id).Scan(&page.ID, &page.PID, &page.CID, &page.VideoID, &page.BVID,
		&page.Title, &page.EpisodeID, &page.EpisodeType, &page.Folder, &page.Path, &page.Status, &page.AudioOnly, &page.M4AOnly, &page.Flat, &page.Enabled, &page.Charge, &page.ChargeAllowed, &filter, &globalFilter, &page.DownloadCover, &page.DownloadNFO, &page.DownloadDanmaku, &page.DownloadSubtitle, &page.DownloadAISubtitle, &page.AISubtitleLanguage, &page.SourceSplitsChapters, &singlePage, &page.ChapterStartMS, &page.ChapterEndMS,
		&page.ChapterSeriesDir, &page.CollectionID, &page.CollectionSeason, &page.CollectionAggregate, &page.SubmissionID, &page.ChapterFirstEpisode, &page.GroupChapterKey)
	if err != nil {
		return page, err
	}
	page.SplitChapters = page.SourceSplitsChapters && singlePage
	page.Filter = decodeStreamFilter(filter)
	if page.Filter == nil {
		page.Filter, err = parseGlobalStreamFilter(globalFilter)
		if err != nil {
			return page, err
		}
	}
	if page.AudioOnly && page.M4AOnly {
		page.DownloadCover = false
		page.DownloadNFO = false
		page.DownloadDanmaku = false
		page.DownloadSubtitle = false
	}
	return page, err
}

func (db *DB) QueuePageDownload(ctx context.Context, id int32) (string, error) {
	if db.ReadOnly {
		return "", ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	page, err := readDownloadPage(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if !page.Enabled || page.CID <= 0 || page.Charge && !page.ChargeAllowed {
		return "", ErrDownloadUnavailable
	}
	taskID, err := queuePageDownload(ctx, tx, id)
	if err != nil {
		return "", err
	}
	return taskID, tx.Commit()
}

func queuePageDownload(ctx context.Context, tx *sql.Tx, id int32) (string, error) {
	spec := downloadPageSpec(id)
	// The last interrupted job still owns its staging directory. Preserve its
	// public ID so the worker can resume partial data and recognize a prior link.
	var taskID string
	err := tx.QueryRowContext(ctx, `UPDATE task_queue SET status='pending',
        attempts=0,available_at=0,cancel_requested=0,lease_token=NULL,lease_until=NULL,
        priority=max(priority,?),last_error='',updated_at=CURRENT_TIMESTAMP
        WHERE id=(SELECT id FROM task_queue WHERE task_type=? AND dedupe_key=? ORDER BY id DESC LIMIT 1)
        AND status IN ('failed','cancelled') AND NOT EXISTS (
            SELECT 1 FROM task_queue active WHERE active.task_type=? AND active.dedupe_key=?
            AND active.status IN ('pending','processing'))
        RETURNING public_id`, spec.Priority, spec.Type, spec.DedupeKey, spec.Type, spec.DedupeKey).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		taskID, err = enqueueTask(ctx, tx, spec)
	}
	return taskID, err
}

func downloadPageSpec(id int32) TaskSpec {
	payload, _ := json.Marshal(DownloadPagePayload{PageID: id})
	return TaskSpec{Type: DownloadFavoritePageTask, DedupeKey: strconv.FormatInt(int64(id), 10), Payload: payload}
}

func (db *DB) RecordPageDownload(ctx context.Context, job Task, page DownloadPage, name string, size int64) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE page SET path=?,download_status=(download_status & ~56) | 56
		WHERE id=? AND cid=? AND (path IS NULL OR path=?)`, name, page.ID, page.CID, name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDownloadUnavailable
	}
	if _, err := tx.ExecContext(ctx, `UPDATE video SET total_file_size_bytes=NULL,path=CASE WHEN path='' THEN ? ELSE path END WHERE id=?`,
		filepath.Dir(name), page.VideoID); err != nil {
		return err
	}
	if err := syncVideoDownloadStatus(ctx, tx, page.VideoID, page.AudioOnly && page.M4AOnly); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET progress_done=?,progress_total=? WHERE public_id=?`, size, size, job.ID); err != nil {
		return err
	}
	if page.DownloadDanmaku {
		spec := danmakuSpec(page.ID)
		spec.Priority = -1
		if _, err := enqueueTask(ctx, tx, spec); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func syncVideoDownloadStatus(ctx context.Context, tx *sql.Tx, videoID int32, skipSidecars bool) error {
	var current uint32
	if err := tx.QueryRowContext(ctx, `SELECT download_status FROM video WHERE id=?`, videoID).Scan(&current); err != nil {
		return err
	}
	var total, mediaDone, coverDone, coverFailed, nfoDone, nfoFailed int
	if err := tx.QueryRowContext(ctx, `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN (download_status & 56)=56 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN (download_status & 7)=7 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN (download_status & 7) BETWEEN 1 AND 6 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN (download_status & 448)=448 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ((download_status >> 6) & 7) BETWEEN 1 AND 6 THEN 1 ELSE 0 END), 0)
		FROM page WHERE video_id=?`, videoID).Scan(&total, &mediaDone, &coverDone, &coverFailed, &nfoDone, &nfoFailed); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}

	next := current
	allMedia := mediaDone == total
	if allMedia {
		next = (next &^ videoPageStatusMask) | videoPageStatusMask
	}

	switch {
	case skipSidecars && allMedia:
		next = (next &^ (videoCoverSlotMask | videoInfoSlotMask)) | videoCoverSlotMask | videoInfoSlotMask
	default:
		if coverDone == total {
			next = (next &^ videoCoverSlotMask) | videoCoverSlotMask
		} else if coverFailed > 0 {
			next = (next &^ videoCoverSlotMask) | 1
		}
		if nfoDone == total {
			next = (next &^ videoInfoSlotMask) | videoInfoSlotMask
		} else if nfoFailed > 0 {
			next = (next &^ videoInfoSlotMask) | (1 << 3)
		}
	}

	if allMedia && (next&videoCoverSlotMask) == videoCoverSlotMask && (next&videoInfoSlotMask) == videoInfoSlotMask {
		next |= videoAuthorSlots
	}
	if (next & videoAllSlotsMask) == videoAllSlotsMask {
		next |= statusComplete
	} else {
		next &^= statusComplete
	}

	if next == current {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE video SET download_status=? WHERE id=?`, next, videoID)
	return err
}

type ActiveDownload struct {
	ID        string `json:"key"`
	Platform  string `json:"platform"`
	Title     string `json:"title"`
	Phase     string `json:"phase"`
	FileName  string `json:"file_name"`
	Done      int64  `json:"downloaded_bytes"`
	Total     int64  `json:"total_bytes"`
	Speed     int64  `json:"speed_bps"`
	ETA       *int64 `json:"eta_seconds"`
	StartedAt string `json:"started_at"`
}

type DownloadTransferProgress struct {
	Phase, FileName              string
	Done, Total, Speed           int64
	AverageSpeed                 *int64
	TransferBytes, TransferNanos int64
}

func (db *DB) UpdateDownloadProgress(ctx context.Context, task Task, p DownloadTransferProgress) error {
	if p.TransferBytes < 0 || p.TransferNanos < 0 || p.Done < 0 || p.Total < -1 || p.Total >= 0 && p.Done > p.Total || p.Speed < 0 || p.AverageSpeed != nil && *p.AverageSpeed < 0 {
		return errors.New("invalid download progress")
	}
	now := time.Now().UnixMilli()
	result, err := db.SQL.ExecContext(ctx, `UPDATE task_queue SET progress_done=?,progress_total=?,
		download_phase=?,download_filename=?,download_speed=?,download_sample_at=?,download_average_speed=COALESCE(?,download_average_speed),
 transfer_bytes=CASE WHEN ? IS NOT NULL THEN ? ELSE transfer_bytes END,
 transfer_nanos=CASE WHEN ? IS NOT NULL THEN ? ELSE transfer_nanos END,updated_at=CURRENT_TIMESTAMP
		WHERE public_id=? AND task_type=? AND lease_token=? AND status='processing' AND lease_until>? AND cancel_requested=0`,
		p.Done, p.Total, p.Phase, p.FileName, p.Speed, now, p.AverageSpeed, p.AverageSpeed, p.TransferBytes, p.AverageSpeed, p.TransferNanos, task.ID, DownloadFavoritePageTask, task.Lease, now)
	return requireOwned(result, err)
}

func (db *DB) ActivePageDownloads(ctx context.Context) ([]ActiveDownload, error) {
	result := []ActiveDownload{}
	if db.ReadOnly {
		return result, nil
	}
	now := time.Now()
	rows, err := db.SQL.QueryContext(ctx, `SELECT v.id,p.id,v.name,p.pid,t.progress_done,t.progress_total,
		t.created_at,t.attempt_started_at,t.download_phase,t.download_filename,
		CASE WHEN t.download_sample_at >= ? THEN t.download_speed ELSE 0 END
		FROM task_queue t JOIN page p ON p.id=CASE WHEN json_valid(t.task_data) THEN json_extract(t.task_data,'$.page_id') END
		JOIN video v ON v.id=p.video_id
		WHERE t.task_type=? AND t.status='processing' AND t.cancel_requested=0 AND t.lease_until>?
		ORDER BY COALESCE(t.attempt_started_at,unixepoch(t.created_at)*1000),t.id`,
		now.Add(-5*time.Second).UnixMilli(), DownloadFavoritePageTask, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		item := ActiveDownload{Platform: "bilibili"}
		var pid int
		var video, page int64
		var started sql.NullInt64
		if err := rows.Scan(&video, &page, &item.Title, &pid, &item.Done, &item.Total,
			&item.StartedAt, &started, &item.Phase, &item.FileName, &item.Speed); err != nil {
			return nil, err
		}
		item.ID = "bilibili:" + strconv.FormatInt(video, 10) + ":" + strconv.FormatInt(page, 10)
		if started.Valid {
			item.StartedAt = time.UnixMilli(started.Int64).Local().Format(time.DateTime)
		}
		if item.Phase == "" {
			item.Phase = "准备下载"
		}
		if item.FileName == "" {
			item.FileName = "P" + strconv.Itoa(pid)
		}
		item.Total = max(0, item.Total)
		if remaining := item.Total - item.Done; item.Speed > 0 && remaining > 0 {
			eta := (remaining-1)/item.Speed + 1
			item.ETA = &eta
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

type DownloadTaskState struct {
	State   string `json:"status"`
	Message string `json:"message"`
}

func (db *DB) PageDownloadState(ctx context.Context, id string) (DownloadTaskState, error) {
	var state DownloadTaskState
	err := db.SQL.QueryRowContext(ctx, "SELECT status,last_error FROM task_queue WHERE public_id=? AND task_type=?",
		id, DownloadFavoritePageTask).Scan(&state.State, &state.Message)
	return state, err
}

// QueueAutomaticPageDownloads schedules new candidates only. A cancelled or
// exhausted task stays terminal until an explicit download request retries it.
func (db *DB) QueueAutomaticPageDownloads(ctx context.Context, job Task, kind ScanSourceKind, sourceID int32, upstreamID string) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	legacyPolicy := ""
	if db.LegacyCatalog {
		legacyPolicy = " AND v.auto_download=1"
	}
	sourceColumn, identityColumn := kind.videoKey(), "bvid"
	typeScope := ""
	args := []any{sourceID, upstreamID, DownloadFavoritePageTask}
	if episodeType := kind.EpisodeType(); episodeType != 0 {
		sourceColumn, identityColumn = "source_id", "ep_id"
		typeScope = " AND v.source_type=f.type AND f.type=?"
		args = append(args, episodeType)
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id FROM page p JOIN video v ON v.id=p.video_id JOIN `+kind.table()+` f ON f.id=v.`+sourceColumn+`
		WHERE f.id=? AND v.`+identityColumn+`=? AND f.enabled=1 AND (v.is_charge_video=0 OR f.download_charge_videos=1)
		AND v.deleted=0 AND v.valid=1 AND p.cid>0 AND p.path IS NULL AND NOT EXISTS
		(SELECT 1 FROM task_queue t WHERE t.task_type=? AND t.dedupe_key=CAST(p.id AS TEXT))`+legacyPolicy+typeScope, args...)
	if err != nil {
		return err
	}
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		spec := downloadPageSpec(id)
		spec.Priority = -1
		if _, err := enqueueTask(ctx, tx, spec); err != nil {
			return err
		}
	}
	return tx.Commit()
}
