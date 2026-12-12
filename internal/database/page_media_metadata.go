package database

import "context"

const (
	PageCoverMask = 7
	PageNFOMask   = 7 << 6
)

type PageMediaMetadata struct {
	VideoTitle string
	PageTitle  string
	Author     string
	Cover      string
	Thumbnail  string
	Plot       string
	Pubtime    string
	Favtime    string
	Duration   int64
	Season     int32
	MultiPage  bool
	Collection bool
}

func (db *DB) PageMediaMetadata(ctx context.Context, id int32) (PageMediaMetadata, error) {
	var item PageMediaMetadata
	err := db.SQL.QueryRowContext(ctx, `SELECT v.name,p.name,v.upper_name,v.cover,COALESCE(p.image,''),
		v.intro,COALESCE(CAST(v.pubtime AS TEXT),''),COALESCE(CAST(v.favtime AS TEXT),''),p.duration,COALESCE(v.season_number,1),
		(SELECT count(*) FROM page sibling WHERE sibling.video_id=v.id)>1,
		s.kind='collection' OR (s.kind='submission' AND NULLIF(trim(v.season_id),'') IS NOT NULL)
		FROM page p JOIN video v ON p.video_id=v.id LEFT JOIN source s ON s.id=v.source_id WHERE p.id=?`, id).
		Scan(&item.VideoTitle, &item.PageTitle, &item.Author, &item.Cover, &item.Thumbnail,
			&item.Plot, &item.Pubtime, &item.Favtime, &item.Duration, &item.Season, &item.MultiPage, &item.Collection)
	return item, err
}

func (db *DB) RecordPageMediaSidecars(ctx context.Context, job Task, page DownloadPage, path string, mask, state int) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE page SET download_status=(download_status & ~?) | ?
		WHERE id=? AND cid=? AND path=?`, mask, state, page.ID, page.CID, path)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return ErrDownloadUnavailable
	}
	if err := syncVideoDownloadStatus(ctx, tx, page.VideoID, false); err != nil {
		return err
	}
	return tx.Commit()
}
