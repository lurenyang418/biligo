package task

import (
	"context"
	"slices"
	"strconv"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func resolveCollectionSeason(ctx context.Context, db *database.DB, client *bilibili.Client, cred bilibili.Credential, job database.Task, id int32, aggregation database.CollectionAggregation) error {
	if !aggregation.Enabled || aggregation.Season > 0 {
		return nil
	}
	// Public collection ordering is preferred. A private or unavailable listing
	// still permits a stable local season assignment.
	lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ref := aggregation.Ref
	items, _, err := client.UserCollections(lookup, cred, ref.MID, 20)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	preferred := 0
	if err == nil {
		kind := "season"
		if ref.Type == bilibili.CollectionSeries {
			kind = "series"
		}
		sid := strconv.FormatInt(ref.SID, 10)
		for index, item := range items {
			if item.SID == sid && item.Type == kind {
				preferred = index + 1
				break
			}
		}
	}
	return db.AssignCollectionSeason(ctx, job, id, preferred)
}

func collectionEpisodeKeys(items []bilibili.FavoriteVideo, aggregation database.CollectionAggregation, canonical map[string]string) []string {
	if aggregation.Ref.Type == bilibili.CollectionSeason && aggregation.OldestFirst && len(items) > 1 {
		first, last := items[0].PublishedAt, items[len(items)-1].PublishedAt
		if last > 0 && first > last {
			slices.Reverse(items)
		}
	}
	ordered := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		key := sourceVideoKey(item)
		if bvid := canonical[key]; bvid != "" {
			key = bvid
		}
		if key != "" && !seen[key] {
			seen[key] = true
			ordered = append(ordered, key)
		}
	}
	return ordered
}
