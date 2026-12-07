package database

import (
	"context"
	"path/filepath"
	"time"
)

type DownloadChapter struct {
	Title, Path, SeriesDir string
	StartMS, EndMS         int64
}

func (db *DB) RecordPageChapters(ctx context.Context, job Task, page DownloadPage, chapters []DownloadChapter, size int64, publish func() error) error {
	if len(chapters) < 2 {
		return ErrDownloadUnavailable
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	var id int32
	err = tx.QueryRowContext(ctx, `UPDATE page SET path=?,name=?,duration=?,download_status=(download_status & ~56) | 56
		WHERE id=? AND pid=1 AND cid=? AND path IS NULL
		AND (SELECT count(*) FROM page sibling WHERE sibling.video_id=page.video_id)=1 RETURNING id`,
		chapters[0].Path, chapters[0].Title, (chapters[0].EndMS-chapters[0].StartMS+999)/1000, page.ID, page.CID).Scan(&id)
	if err != nil {
		return err
	}
	for index, chapter := range chapters {
		pageID := id
		if index > 0 {
			duration := (chapter.EndMS - chapter.StartMS + 999) / 1000
			query := `INSERT INTO page(video_id,pid,cid,name,path,height,image,download_status,duration)
				SELECT video_id,?,cid,?,?,height,image,56,? FROM page WHERE id=? RETURNING id`
			args := []any{index + 1, chapter.Title, chapter.Path, duration, id}
			if db.LegacyCatalog {
				query = `INSERT INTO page(video_id,pid,cid,name,path,height,image,download_status,width,duration,created_at)
					SELECT video_id,?,cid,?,?,height,image,56,width,?,? FROM page WHERE id=? RETURNING id`
				args = []any{index + 1, chapter.Title, chapter.Path,
					duration, legacyTimestamp(time.Now().Unix()), id}
			}
			if err := tx.QueryRowContext(ctx, query, args...).Scan(&pageID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO biligo_page_chapters(page_id,source_page_id,start_ms,end_ms,series_dir) VALUES(?,?,?,?,?)",
			pageID, id, chapter.StartMS, chapter.EndMS, chapter.SeriesDir); err != nil {
			return err
		}
		if page.DownloadDanmaku {
			spec := danmakuSpec(pageID)
			spec.Priority = -1
			if _, err := enqueueTask(ctx, tx, spec); err != nil {
				return err
			}
		}
	}
	mediaDir := chapters[0].SeriesDir
	if mediaDir == "" {
		mediaDir = filepath.Dir(chapters[0].Path)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE video SET total_file_size_bytes=?,path=CASE WHEN path='' THEN ? ELSE path END WHERE id=?`,
		size, mediaDir, page.VideoID); err != nil {
		return err
	}
	if err := syncVideoDownloadStatus(ctx, tx, page.VideoID, page.AudioOnly && page.M4AOnly); err != nil {
		return err
	}
	if db.LegacyCatalog {
		if _, err := tx.ExecContext(ctx, "UPDATE video SET single_page=0 WHERE id=?", page.VideoID); err != nil {
			return err
		}
	}
	if err := publish(); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) ChapterPageIDs(ctx context.Context, sourceID int32) ([]int32, error) {
	rows, err := db.SQL.QueryContext(ctx, "SELECT page_id FROM biligo_page_chapters WHERE source_page_id=? ORDER BY start_ms", sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
