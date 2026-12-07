package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
)

const groupChaptersVersion = "group-chapters-v1"
const groupChaptersSchema = `CREATE TABLE biligo_group_chapter_plan (
	page_id INTEGER PRIMARY KEY REFERENCES page(id) ON DELETE CASCADE, cid INTEGER NOT NULL,
	group_key TEXT NOT NULL, first_episode INTEGER NOT NULL, slots INTEGER NOT NULL, ranges TEXT NOT NULL
)`

type GroupChapterPage struct {
	ID                           int32
	BVID, Path                   string
	CID                          int64
	CanSplit                     bool
	Eligible                     bool
	PublishedSlots, First, Slots int
}

type GroupChapterPlan struct {
	CID    int64
	First  int
	Ranges json.RawMessage
}

func (db *DB) GroupChapterPlan(ctx context.Context, page DownloadPage) (GroupChapterPlan, error) {
	var result GroupChapterPlan
	var raw []byte
	err := db.SQL.QueryRowContext(ctx, "SELECT cid,first_episode,ranges FROM biligo_group_chapter_plan WHERE page_id=? AND group_key=?", page.ID, page.GroupChapterKey).
		Scan(&result.CID, &result.First, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	result.Ranges = raw
	return result, err
}

func (db *DB) GroupChapterPages(ctx context.Context, page DownloadPage) ([]GroupChapterPage, error) {
	return groupChapterPages(ctx, db.SQL, page)
}

func groupChapterPages(ctx context.Context, reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, page DownloadPage) ([]GroupChapterPage, error) {
	where, order := "v.collection_id=?", "COALESCE(NULLIF(v.episode_number,0),v.id),v.id,p.pid"
	var args []any
	if page.CollectionAggregate {
		args = []any{page.CollectionID}
	} else {
		where = `v.submission_id=? AND NULLIF(trim(v.season_id),'') IS NOT NULL AND
			's:'||v.submission_id||':'||trim(v.season_id)=?`
		order = "v.pubtime,v.id,p.pid"
		args = []any{page.SubmissionID, page.GroupChapterKey}
	}
	rows, err := reader.QueryContext(ctx, `SELECT p.id,v.bvid,p.cid,COALESCE(p.path,''),
		p.pid=1 AND (SELECT count(*) FROM page WHERE video_id=v.id)=1 AND
			(v.is_charge_video=0 OR ?),
		v.deleted=0 AND v.valid=1 AND p.cid>0,max(1,(SELECT count(*) FROM biligo_page_chapters WHERE source_page_id=p.id)),
		COALESCE(plan.first_episode,0),COALESCE(plan.slots,0)
		FROM page p JOIN video v ON v.id=p.video_id
		LEFT JOIN biligo_group_chapter_plan plan ON plan.page_id=p.id AND plan.group_key=?
		LEFT JOIN biligo_page_chapters chapter ON chapter.page_id=p.id
		WHERE (v.deleted=0 AND v.valid=1 AND p.cid>0 OR plan.first_episode IS NOT NULL OR p.path<>'') AND `+where+`
		AND (chapter.page_id IS NULL OR chapter.page_id=chapter.source_page_id) ORDER BY `+order, append([]any{page.ChargeAllowed, page.GroupChapterKey}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []GroupChapterPage
	for rows.Next() {
		var item GroupChapterPage
		if err := rows.Scan(&item.ID, &item.BVID, &item.CID, &item.Path, &item.CanSplit, &item.Eligible, &item.PublishedSlots, &item.First, &item.Slots); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

var storedEpisodePattern = regexp.MustCompile(`(?i)^S[0-9]+E([0-9]{1,9})([^0-9]|$)`)

// ReserveGroupChapterPages publishes one immutable snapshot per page. Earlier
// reservations, including those left by a stopped worker, keep their numbers.
func (db *DB) ReserveGroupChapterPages(ctx context.Context, job Task, page DownloadPage, prepared map[int32]GroupChapterPlan) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	pages, err := groupChapterPages(ctx, tx, page)
	if err != nil {
		return err
	}
	tail, ordinal := 0, 0
	for _, item := range pages {
		ordinal += item.PublishedSlots
		if item.Path != "" {
			tail = max(tail, ordinal)
			if match := storedEpisodePattern.FindStringSubmatch(filepath.Base(item.Path)); match != nil {
				first, _ := strconv.Atoi(match[1])
				tail = max(tail, first+item.PublishedSlots-1)
			}
		}
		tail = max(tail, item.First+item.Slots-1)
	}
	for _, item := range pages {
		if !item.Eligible || item.First > 0 || item.Path != "" {
			continue
		}
		input, ok := prepared[item.ID]
		if !ok || input.CID != item.CID {
			continue
		}
		var ranges []json.RawMessage
		if err := json.Unmarshal(input.Ranges, &ranges); err != nil {
			return err
		}
		slots := max(1, len(ranges))
		if _, err := tx.ExecContext(ctx, `INSERT INTO biligo_group_chapter_plan(page_id,cid,group_key,first_episode,slots,ranges)
			VALUES(?,?,?,?,?,?) ON CONFLICT(page_id) DO UPDATE SET cid=excluded.cid,group_key=excluded.group_key,
			first_episode=excluded.first_episode,slots=excluded.slots,ranges=excluded.ranges
			WHERE group_key<>excluded.group_key`, item.ID, item.CID, page.GroupChapterKey, tail+1, slots, string(input.Ranges)); err != nil {
			return err
		}
		tail += slots
	}
	return tx.Commit()
}
