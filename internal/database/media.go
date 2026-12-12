package database

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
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
	var kindRaw string
	var epID string
	if id, numeric := mediaID(key); numeric {
		err = tx.QueryRowContext(ctx, `SELECT video.bvid, video.name || ' - ' || page.name,
			COALESCE(s.kind,''), video.ep_id FROM page JOIN video ON video.id=page.video_id
			LEFT JOIN source s ON s.id=video.source_id WHERE page.id=?`, id).
			Scan(&link.BVID, &link.Title, &kindRaw, &epID)
		if err == nil {
			fillLinkSource(&link, kindRaw, epID)
			return link, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return link, err
		}
	}
	where, param := mediaVideoKey(key)
	if err := tx.QueryRowContext(ctx, `SELECT video.bvid, video.name, COALESCE(s.kind,''), video.ep_id
		FROM video LEFT JOIN source s ON s.id=video.source_id WHERE `+where+
		" AND EXISTS (SELECT 1 FROM page WHERE page.video_id=video.id) ORDER BY video.id LIMIT 1", param).
		Scan(&link.BVID, &link.Title, &kindRaw, &epID); err != nil {
		return link, err
	}
	fillLinkSource(&link, kindRaw, epID)
	return link, tx.Commit()
}

func fillLinkSource(link *VideoLink, kindRaw, epID string) {
	if epType := ScanSourceKind(kindRaw).EpisodeType(); epType != 0 {
		v := int32(epType)
		link.SourceType = &v
	}
	if epID != "" {
		e := epID
		link.EpisodeID = &e
	}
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
