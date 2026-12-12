package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
)

var (
	ErrVideoSchema     = errors.New("video schema is unavailable")
	ErrVideoPagination = errors.New("invalid video pagination")
)

type VideoListQuery struct {
	Collection     *int32  `form:"collection" json:"collection"`
	Favorite       *int32  `form:"favorite" json:"favorite"`
	Submission     *int32  `form:"submission" json:"submission"`
	WatchLater     *int32  `form:"watch_later" json:"watch_later"`
	Bangumi        *int32  `form:"bangumi" json:"bangumi"`
	Pugv           *int32  `form:"pugv" json:"pugv"`
	Query          *string `form:"query" json:"query"`
	Page           *uint64 `form:"page" json:"page"`
	PageSize       *uint64 `form:"page_size" json:"page_size"`
	ShowFailedOnly bool    `form:"show_failed_only" json:"show_failed_only"`
	MinHeight      *uint32 `form:"min_height" json:"min_height"`
	MaxHeight      *uint32 `form:"max_height" json:"max_height"`
	Resolution     *uint32 `form:"resolution" json:"resolution"`
	SortBy         string  `form:"sort_by" json:"sort_by"`
	SortOrder      string  `form:"sort_order" json:"sort_order"`
	Force          bool    `form:"force" json:"force"`
}

type VideoList struct {
	Videos               []VideoInfo `json:"videos"`
	TotalCount           int64       `json:"total_count"`
	FileSizeStatsPending bool        `json:"file_size_stats_pending"`
}

type VideoInfo struct {
	ID             int32     `json:"id"`
	BVID           string    `json:"bvid"`
	Name           string    `json:"name"`
	UpperName      string    `json:"upper_name"`
	Path           string    `json:"path"`
	Category       int32     `json:"category"`
	DownloadStatus [5]uint32 `json:"download_status"`
	Cover          string    `json:"cover"`
	Valid          bool      `json:"valid"`
	IsChargeVideo  bool      `json:"is_charge_video"`
	SkipReason     *string   `json:"skip_reason,omitempty"`
	BangumiTitle   string    `json:"bangumi_title,omitempty"`
	BangumiSeason  string    `json:"-"`
	BangumiEpisode string    `json:"-"`
}

func (q VideoListQuery) pagination() (limit, offset int64, err error) {
	if q.Page == nil || q.PageSize == nil {
		return 10, 0, nil
	}
	if *q.PageSize == 0 || *q.PageSize > math.MaxInt64 || *q.Page > math.MaxInt64 / *q.PageSize {
		return 0, 0, ErrVideoPagination
	}
	return int64(*q.PageSize), int64(*q.Page * *q.PageSize), nil
}

func (q VideoListQuery) order() string {
	direction := " DESC"
	if q.SortOrder == "asc" {
		direction = " ASC"
	}
	switch q.SortBy {
	case "name", "upper_name", "created_at", "pubtime":
		return "video." + q.SortBy + direction
	case "is_charge_video":
		return "video.is_charge_video" + direction + ", video.id DESC"
	case "file_size":
		return "COALESCE(video.total_file_size_bytes, 0)" + direction + ", video.id" + direction
	default:
		return "video.id" + direction
	}
}

func (q VideoListQuery) heightBounds() (*uint32, *uint32) {
	if q.MinHeight != nil || q.MaxHeight != nil || q.Resolution == nil {
		return q.MinHeight, q.MaxHeight
	}
	ranges := map[uint32][2]uint32{
		360: {0, 419}, 480: {420, 599}, 720: {600, 899},
		1080: {900, 1259}, 1440: {1260, 1799}, 2160: {1800, 99999},
	}
	bounds, ok := ranges[*q.Resolution]
	if !ok {
		return nil, nil
	}
	return &bounds[0], &bounds[1]
}

func (q VideoListQuery) where(showDeleted bool) (string, []any) {
	var clauses []string
	var args []any
	if !showDeleted {
		clauses = append(clauses, "video.deleted = 0")
	}

	sourceFilters := []struct {
		kind ScanSourceKind
		id   *int32
	}{
		{BangumiKind, q.Bangumi},
		{PugvKind, q.Pugv},
		{CollectionKind, q.Collection},
		{FavoriteKind, q.Favorite},
		{SubmissionKind, q.Submission},
		{WatchLaterKind, q.WatchLater},
	}
	for _, f := range sourceFilters {
		if f.id != nil {
			clauses = append(clauses, "video.source_id = ?", "EXISTS (SELECT 1 FROM source s WHERE s.id = video.source_id AND s.kind = ?)")
			args = append(args, *f.id, string(f.kind))
		}
	}
	clauses = append(clauses, "(video.is_charge_video = 0 OR NOT EXISTS (SELECT 1 FROM source s WHERE s.id = video.source_id AND s.download_charge_videos = 0))")
	if q.Query != nil {
		clauses = append(clauses, "(video.name LIKE ? OR video.path LIKE ?)")
		keyword := "%" + *q.Query + "%"
		args = append(args, keyword, keyword)
	}
	if q.ShowFailedOnly {
		var failed []string
		for i := range 5 {
			failed = append(failed, fmt.Sprintf("((video.download_status >> %d) & 7) BETWEEN 1 AND 6", i*3))
		}
		clauses = append(clauses, "("+strings.Join(failed, " OR ")+")")
	}
	if min, max := q.heightBounds(); min != nil || max != nil {
		height := []string{"page.video_id = video.id"}
		if min != nil {
			height = append(height, "page.height >= ?")
			args = append(args, *min)
		}
		if max != nil {
			height = append(height, "page.height <= ?")
			args = append(args, *max)
		}
		clauses = append(clauses, "EXISTS (SELECT 1 FROM page WHERE "+strings.Join(height, " AND ")+")")
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func (db *DB) ListVideos(ctx context.Context, q VideoListQuery) (VideoList, error) {
	result := VideoList{Videos: []VideoInfo{}}
	limit, offset, err := q.pagination()
	if err != nil {
		return result, err
	}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	present, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil {
		return result, err
	}
	if !present {
		return result, tx.Commit()
	}

	showDeleted, err := readShowDeleted(ctx, tx)
	if err != nil {
		return result, err
	}

	where, args := q.where(showDeleted)
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM video"+where, args...).Scan(&result.TotalCount); err != nil {
		return result, err
	}
	if q.SortBy == "file_size" && !db.ReadOnly && result.TotalCount > 0 {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM video"+where+
			" AND "+missingVideoSize+")", args...).Scan(&result.FileSizeStatsPending); err != nil {
			return result, err
		}
	}
	if offset >= result.TotalCount {
		return result, tx.Commit()
	}
	result.Videos, err = readVideoRows(ctx, tx, where, q.order(), append(args, limit, offset))
	if err != nil {
		return result, err
	}
	if err := resolveVideoTitles(ctx, tx, result.Videos); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func videoTablesPresent(ctx context.Context, tx *sql.Tx, readOnly bool) (bool, error) {
	var videos, pages bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='video'),
		EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='page')`).Scan(&videos, &pages); err != nil {
		return false, err
	}
	if !videos && !pages && !readOnly {
		// The current biligo bootstrap creates configuration tables only.
		return false, nil
	}
	if !videos || !pages {
		return false, ErrVideoSchema
	}

	return true, nil
}

func readShowDeleted(ctx context.Context, reader settingReader) (bool, error) {
	var showDeleted bool
	var raw string
	err := reader.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name='scan_deleted_videos'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), &showDeleted); err != nil {
		return false, fmt.Errorf("decode scan_deleted_videos: %w", err)
	}
	return showDeleted, nil
}

func readVideoRows(ctx context.Context, tx *sql.Tx, where, order string, args []any) ([]VideoInfo, error) {
	rows, err := tx.QueryContext(ctx, `SELECT video.id, video.bvid, video.name, video.upper_name, video.path, video.category,
		video.download_status, video.cover, video.valid, video.is_charge_video, video.skip_reason,
		COALESCE(CASE WHEN s.kind='bangumi' THEN video.season_id END,''),
		COALESCE(CASE WHEN s.kind='bangumi' THEN video.ep_id END,'')
		FROM video LEFT JOIN source s ON s.id = video.source_id`+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	videos := []VideoInfo{}
	for rows.Next() {
		var video VideoInfo
		var status uint32
		if err := rows.Scan(&video.ID, &video.BVID, &video.Name, &video.UpperName, &video.Path,
			&video.Category, &status, &video.Cover, &video.Valid, &video.IsChargeVideo, &video.SkipReason,
			&video.BangumiSeason, &video.BangumiEpisode); err != nil {
			return nil, err
		}
		video.DownloadStatus = decodeDownloadStatus(status)
		videos = append(videos, video)
	}
	return videos, rows.Err()
}

func decodeDownloadStatus(status uint32) (states [5]uint32) {
	for i := range states {
		states[i] = (status >> (3 * i)) & 7
	}
	return states
}

func placeholderTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "已失效视频", "失效视频":
		return true
	default:
		return false
	}
}

func resolveVideoTitles(ctx context.Context, tx *sql.Tx, videos []VideoInfo) error {
	var ids []any
	byID := make(map[int32]*VideoInfo)
	for i := range videos {
		video := &videos[i]
		if !video.Valid && placeholderTitle(video.Name) {
			ids = append(ids, video.ID)
			byID[video.ID] = video
		}
	}
	for len(ids) != 0 {
		n := min(len(ids), 500)
		if err := readFallbackTitles(ctx, tx, ids[:n], byID); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

func readFallbackTitles(ctx context.Context, tx *sql.Tx, ids []any, byID map[int32]*VideoInfo) error {
	marks := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := tx.QueryContext(ctx, "SELECT video_id, name, path FROM page WHERE video_id IN ("+marks+") ORDER BY video_id, pid", ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int32
		var name string
		var path *string
		if err := rows.Scan(&id, &name, &path); err != nil {
			return err
		}
		video := byID[id]
		if !placeholderTitle(video.Name) {
			continue
		}
		video.Name = fallbackVideoTitle(video.Name, name, path)
	}
	return rows.Err()
}

func fallbackVideoTitle(current, pageName string, path *string) string {
	if !placeholderTitle(pageName) {
		return strings.TrimSpace(pageName)
	}
	if path == nil || *path == "" {
		return current
	}
	name := filepath.Base(*path)
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return current
	}
	if ext := filepath.Ext(name); ext != name {
		name = strings.TrimSuffix(name, ext)
	}
	if placeholderTitle(name) {
		return current
	}
	return strings.TrimSpace(name)
}
