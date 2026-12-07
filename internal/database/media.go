package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

type VideoMedia struct {
	Path         *string
	Pages        []MediaPage
	SeasonNumber *int32
}

type MediaPage struct {
	Path  *string
	Image *string
}

type VideoLink struct {
	BVID       string  `json:"bvid"`
	Title      string  `json:"title"`
	SourceType *int32  `json:"-"`
	EpisodeID  *string `json:"-"`
}

// PlayStreamCache reads a fresh playback response for one page.
func (db *DB) PlayStreamCache(ctx context.Context, pageID int32, maxAge time.Duration, dst any) (bool, error) {
	var payload string
	var updated int64
	err := db.SQL.QueryRowContext(ctx, `SELECT payload_json, updated_at FROM biligo_page_play_stream_cache WHERE page_id=?`, pageID).Scan(&payload, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if time.Since(time.Unix(updated, 0)) > maxAge {
		return false, nil
	}
	if err := json.Unmarshal([]byte(payload), dst); err != nil {
		return false, err
	}
	return true, nil
}

// SavePlayStreamCache stores the already validated playback response.
func (db *DB) SavePlayStreamCache(ctx context.Context, pageID int32, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = db.SQL.ExecContext(ctx, `INSERT INTO biligo_page_play_stream_cache(page_id,payload_json,updated_at) VALUES(?,?,?)
		ON CONFLICT(page_id) DO UPDATE SET payload_json=excluded.payload_json,updated_at=excluded.updated_at`, pageID, string(payload), time.Now().Unix())
	return err
}

func (db *DB) VideoMedia(ctx context.Context, key string, pageFirst bool) (VideoMedia, error) {
	var media VideoMedia
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return media, err
	}
	defer tx.Rollback()
	present, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil {
		return media, err
	}
	if !present {
		return media, sql.ErrNoRows
	}
	id, numeric := mediaID(key)
	if numeric && pageFirst {
		err = tx.QueryRowContext(ctx, "SELECT CASE WHEN video.deleted=0 THEN page.path END FROM page JOIN video ON video.id=page.video_id WHERE page.id=?", id).Scan(&media.Path)
		if err == nil {
			// A numeric page ID takes priority even if that page has no file.
			return media, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return media, err
		}
	}
	var videoID int32
	where, param := mediaVideoKey(key)
	if err := tx.QueryRowContext(ctx, "SELECT id, path, season_number FROM video WHERE "+where+" AND deleted=0 ORDER BY video.id LIMIT 1", param).
		Scan(&videoID, &media.Path, &media.SeasonNumber); err != nil {
		return media, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT path, image FROM page WHERE video_id = ? ORDER BY pid, id", videoID)
	if err != nil {
		return media, err
	}
	defer rows.Close()
	for rows.Next() {
		var page MediaPage
		if err := rows.Scan(&page.Path, &page.Image); err != nil {
			return media, err
		}
		media.Pages = append(media.Pages, page)
	}
	if err := rows.Err(); err != nil {
		return media, err
	}
	return media, tx.Commit()
}

func (db *DB) VideoLink(ctx context.Context, key string) (VideoLink, error) {
	var link VideoLink
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return link, err
	}
	defer tx.Rollback()
	present, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil {
		return link, err
	}
	if !present {
		return link, sql.ErrNoRows
	}
	if id, numeric := mediaID(key); numeric {
		err = tx.QueryRowContext(ctx, `SELECT video.bvid, video.name || ' - ' || page.name,
			video.source_type, video.ep_id FROM page JOIN video ON video.id=page.video_id WHERE page.id=?`, id).
			Scan(&link.BVID, &link.Title, &link.SourceType, &link.EpisodeID)
		if err == nil {
			return link, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return link, err
		}
	}
	where, param := mediaVideoKey(key)
	if err := tx.QueryRowContext(ctx, `SELECT bvid, name, source_type, ep_id FROM video WHERE `+where+
		" AND EXISTS (SELECT 1 FROM page WHERE page.video_id=video.id) ORDER BY video.id LIMIT 1", param).
		Scan(&link.BVID, &link.Title, &link.SourceType, &link.EpisodeID); err != nil {
		return link, err
	}
	return link, tx.Commit()
}

func mediaID(key string) (int32, bool) {
	id, err := strconv.ParseInt(key, 10, 32)
	return int32(id), err == nil
}

func mediaVideoKey(key string) (string, any) {
	if id, numeric := mediaID(key); numeric {
		return "video.id=?", id
	}
	return "video.bvid=?", key
}

// PageMediaPath resolves a page ID without falling back to a video with the same ID.
func (db *DB) PageMediaPath(ctx context.Context, id int32) (*string, error) {
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	present, err := videoTablesPresent(ctx, tx, db.ReadOnly)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, sql.ErrNoRows
	}
	var path *string
	if err := tx.QueryRowContext(ctx, "SELECT page.path FROM page JOIN video ON video.id=page.video_id WHERE page.id=? AND video.deleted=0", id).Scan(&path); err != nil {
		return nil, err
	}
	return path, tx.Commit()
}

type VideoPlayPage struct {
	PageID     int32
	VideoID    int32
	BVID       string
	Title      string
	CID        int64
	Duration   int64
	SourceType *int32
	EpisodeID  *string
}

// VideoPlayPage resolves a page ID, video ID, or BVID to the upstream playback identity.
func (db *DB) VideoPlayPage(ctx context.Context, key string) (VideoPlayPage, error) {
	var page VideoPlayPage
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if present, err := videoTablesPresent(ctx, tx, db.ReadOnly); err != nil {
		return page, err
	} else if !present {
		return page, sql.ErrNoRows
	}
	if id, numeric := mediaID(key); numeric {
		var deleted bool
		err = tx.QueryRowContext(ctx, `SELECT p.id,v.id,v.bvid,v.name || ' - ' || p.name,p.cid,p.duration,v.source_type,v.ep_id,v.deleted
			FROM page p JOIN video v ON v.id=p.video_id WHERE p.id=?`, id).Scan(
			&page.PageID, &page.VideoID, &page.BVID, &page.Title, &page.CID, &page.Duration, &page.SourceType, &page.EpisodeID, &deleted)
		if err == nil {
			if deleted {
				return page, sql.ErrNoRows
			}
			return page, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return page, err
		}
	}
	where, value := mediaVideoKey(key)
	err = tx.QueryRowContext(ctx, `SELECT p.id,v.id,v.bvid,v.name || ' - ' || p.name,p.cid,p.duration,v.source_type,v.ep_id
		FROM video v JOIN page p ON p.video_id=v.id WHERE `+where+` AND v.deleted=0 ORDER BY p.pid,p.id LIMIT 1`, value).Scan(
		&page.PageID, &page.VideoID, &page.BVID, &page.Title, &page.CID, &page.Duration, &page.SourceType, &page.EpisodeID)
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}
