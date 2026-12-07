package task

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func prepareGroupedChapters(ctx context.Context, db *database.DB, client *bilibili.Client, job database.Task, page database.DownloadPage) (database.GroupChapterPlan, error) {
	plan, err := db.GroupChapterPlan(ctx, page)
	if err != nil || plan.First > 0 {
		return plan, err
	}
	pages, err := db.GroupChapterPages(ctx, page)
	if err != nil {
		return plan, err
	}
	if !page.SourceSplitsChapters && !slices.ContainsFunc(pages, func(item database.GroupChapterPage) bool { return item.First > 0 }) {
		return plan, nil
	}
	cred, err := db.Credential(ctx)
	if err != nil {
		return plan, err
	}
	prepared := make(map[int32]database.GroupChapterPlan)
	for _, item := range pages {
		if !item.Eligible || item.First > 0 || item.Path != "" {
			if item.ID == page.ID {
				break
			}
			continue
		}
		var ranges []chapterRange
		if item.CanSplit && page.SourceSplitsChapters {
			lookup, cancel := context.WithTimeout(ctx, 12*time.Second)
			points, fetchErr := client.Chapters(lookup, cred, item.BVID, item.CID)
			cancel()
			if ctx.Err() != nil {
				return plan, ctx.Err()
			}
			if fetchErr == nil {
				ranges, _ = planChapterRanges(points)
			}
		}
		raw, err := json.Marshal(ranges)
		if err != nil {
			return plan, err
		}
		prepared[item.ID] = database.GroupChapterPlan{CID: item.CID, Ranges: raw}
		if item.ID == page.ID {
			break
		}
	}
	if err := db.ReserveGroupChapterPages(ctx, job, page, prepared); err != nil {
		return plan, err
	}
	return db.GroupChapterPlan(ctx, page)
}
