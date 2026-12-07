package task

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func SourceSyncHandler(db *database.DB, client *bilibili.Client, kind database.ScanSourceKind, autoDownload bool) Handler {
	return func(ctx context.Context, job database.Task, progress func(int64, int64) error) error {
		var target database.ScanSourcePayload
		if err := json.Unmarshal(job.Payload, &target); err != nil {
			return err
		}
		source, err := db.ScanSource(ctx, kind, target.SourceID)
		if err != nil {
			return err
		}
		if !source.Enabled {
			return nil
		}
		credentials, err := db.Credential(ctx)
		if err != nil {
			return err
		}
		policy, err := db.ReadSourcePolicy(ctx, kind, source.ID)
		if err != nil {
			return err
		}
		matcher, err := policy.Matcher()
		if err != nil {
			return err
		}
		var aggregation database.CollectionAggregation
		if kind == database.CollectionKind {
			aggregation, err = db.CollectionAggregation(ctx, source.ID)
			if err != nil {
				return err
			}
			if err := resolveCollectionSeason(ctx, db, client, credentials, job, source.ID, aggregation); err != nil {
				return err
			}
		}

		known, err := db.SyncedSourceVideos(ctx, kind, source.ID)
		if err != nil {
			return err
		}
		var latest, done int64
		seen := make(map[string]bool)
		var collectionOrder []bilibili.FavoriteVideo
		canonical := make(map[string]string)
		downloadAfterOrder := make(map[string]bool)
		remaining := maps.Clone(source.Submission.Selected)
		firstPage, offset := 1, ""
		var resume *database.SubmissionCheckpoint
		var policyDigest [32]byte
		var membershipKeys map[string]*string
		var seasonalSubmission bool
		if kind == database.SubmissionKind {
			names, err := db.NamingSettings(ctx)
			if err != nil {
				return err
			}
			seasonalSubmission = names.SubmissionSeasonal()
			if seasonalSubmission {
				membershipKeys, err = db.SubmissionMembershipKeys(ctx, source.ID)
				if err != nil {
					return err
				}
			}
			resume, err = db.ReadSubmissionCheckpoint(ctx, job)
			if err != nil {
				return err
			}
			policyJSON, _ := json.Marshal([]any{policy, source.Submission, autoDownload, seasonalSubmission})
			policyDigest = sha256.Sum256(policyJSON)
			if resume != nil && resume.PolicyDigest == policyDigest &&
				resume.Page >= 1 && resume.Page <= 1000 && resume.Index >= 0 && resume.Done >= 0 {
				firstPage, offset = resume.Page, resume.Offset
				remaining, latest, done = resume.Remaining, resume.Latest, resume.Done
				if resume.DeferredDownloads != nil {
					downloadAfterOrder = resume.DeferredDownloads
				}
			} else {
				resume = nil
			}
		}
		queueDownload := func(bvid string) error {
			if !autoDownload {
				return nil
			}
			if aggregation.Enabled || seasonalSubmission {
				downloadAfterOrder[bvid] = true
				return nil
			}
			return db.QueueAutomaticPageDownloads(ctx, job, kind, source.ID, bvid)
		}
		persist := func(key string, item bilibili.FavoriteVideo, video bilibili.Video) error {
			pages := video.Pages
			if len(pages) == 0 {
				var err error
				pages, err = client.Pages(ctx, credentials, key)
				if err != nil {
					return fmt.Errorf("read video pages: %w", err)
				}
			}
			if len(pages) == 0 {
				return bilibili.ErrUpstream
			}
			for _, page := range pages {
				if page.Index <= 0 || page.CID <= 0 {
					return bilibili.ErrUpstream
				}
			}
			if err := db.SaveSourceVideo(ctx, job, kind, source, item, video, pages); err != nil {
				return err
			}
			if aggregation.Enabled && key != video.BVID {
				canonical[key] = video.BVID
			}
			if err := queueDownload(video.BVID); err != nil {
				return err
			}
			latest = max(latest, item.FavoritedAt)
			done++
			return progress(done, -1)
		}
		if err := progress(done, -1); err != nil {
			return err
		}
		pager, err := sourcePager(ctx, client, credentials, kind, source, offset, aggregation)
		if err != nil {
			return err
		}
		for pageNumber := firstPage; pageNumber <= 1000; pageNumber++ {
			folder, err := pager(ctx, pageNumber)
			if err != nil {
				return err
			}
			if aggregation.Enabled {
				collectionOrder = append(collectionOrder, folder.Videos...)
			}
			var pageDigest [32]byte
			firstItem := 0
			if kind == database.SubmissionKind {
				items, _ := json.Marshal(folder.Videos)
				pageDigest = sha256.Sum256(items)
			}
			if resume != nil {
				previous := resume
				resume = nil
				if pageDigest != previous.PageDigest || previous.Index > len(folder.Videos) {
					// An offset-based page may have shifted since the last attempt.
					offset, pageNumber, done, latest = "", 0, 0, 0
					remaining = maps.Clone(source.Submission.Selected)
					clear(downloadAfterOrder)
					pager, err = sourcePager(ctx, client, credentials, kind, source, offset, aggregation)
					if err != nil {
						return err
					}
					if err := progress(done, -1); err != nil {
						return err
					}
					continue
				}
				firstItem = previous.Index
			}
			saveCheckpoint := func(index int) error {
				if kind != database.SubmissionKind {
					return nil
				}
				return db.SaveSubmissionCheckpoint(ctx, job, database.SubmissionCheckpoint{
					Page: pageNumber, Index: index, Offset: offset, PageDigest: pageDigest, PolicyDigest: policyDigest,
					Remaining: remaining, Latest: latest, Done: done, DeferredDownloads: downloadAfterOrder,
				})
			}
			pastSubscription := source.Submission.CreatedAt > 0
			for index, item := range folder.Videos {
				isNew := source.Submission.CreatedAt > 0 && item.PublishedAt > source.Submission.CreatedAt
				pastSubscription = pastSubscription && !isNew && item.PublishedAt > 0
				if index < firstItem {
					continue
				}
				if remaining != nil {
					delete(remaining, item.BVID)
					if !isNew && !source.Submission.Selected[item.BVID] {
						continue
					}
				}
				needsDuration := item.Duration <= 0 && (policy.MinDuration != nil || policy.MaxDuration != nil)
				needsDate := item.PublishedAt <= 0 && (policy.PublishedAfter != nil || policy.PublishedBefore != nil)
				checkDetail := (kind == database.CollectionKind || kind == database.SubmissionKind) && (needsDuration || needsDate)
				if !checkDetail && !matcher.Allows(item.Title, item.Duration, item.PublishedAt) {
					continue
				}
				key := sourceVideoKey(item)
				if key == "" || seen[key] {
					continue
				}
				seen[key] = true
				membership := membershipKeys[key]
				needsMembership := seasonalSubmission && (membership == nil || item.SeasonID != "" && item.SeasonID != *membership)
				if saved, exists := known[key]; exists && saved == item.FavoritedAt && !checkDetail && !needsMembership {
					latest = max(latest, item.FavoritedAt)
					if err := queueDownload(key); err != nil {
						return err
					}
					continue
				}
				video, err := readSourceVideo(ctx, client, credentials, key)
				if err != nil {
					return err
				}
				if video.BVID == "" {
					continue
				}
				if item.BVID != "" && video.BVID != item.BVID {
					return bilibili.ErrUpstream
				}
				if checkDetail {
					duration, published := item.Duration, item.PublishedAt
					if needsDuration {
						duration = video.Duration
					}
					if needsDate {
						published = video.PublishedAt
					}
					if !matcher.Allows(item.Title, duration, published) {
						continue
					}
				}
				if err := persist(key, item, video); err != nil {
					return err
				}
				if err := saveCheckpoint(index + 1); err != nil {
					return err
				}
			}
			if err := saveCheckpoint(len(folder.Videos)); err != nil {
				return err
			}
			if !folder.More || !source.Submission.UseDynamic && remaining != nil && len(remaining) == 0 && pastSubscription {
				if aggregation.Enabled {
					ordered := collectionEpisodeKeys(collectionOrder, aggregation, canonical)
					if err := db.RecordCollectionEpisodeOrder(ctx, job, source.ID, ordered); err != nil {
						return err
					}
					for _, bvid := range ordered {
						if downloadAfterOrder[bvid] {
							if err := db.QueueAutomaticPageDownloads(ctx, job, kind, source.ID, bvid); err != nil {
								return err
							}
						}
					}
				}
				// A selected historical upload may no longer appear in the feed.
				for _, bvid := range slices.Sorted(maps.Keys(remaining)) {
					if _, exists := known[bvid]; exists && (!seasonalSubmission || membershipKeys[bvid] != nil) {
						if seasonalSubmission {
							if err := queueDownload(bvid); err != nil {
								return err
							}
						}
						continue
					}
					video, err := readSourceVideo(ctx, client, credentials, bvid)
					if err != nil {
						return err
					}
					if video.BVID != bvid || video.Owner.ID != source.Submission.UID {
						continue
					}
					published := video.PublishedAt
					if published <= 0 {
						published = video.CreatedAt
					}
					if !matcher.Allows(video.Title, video.Duration, published) {
						continue
					}
					item := bilibili.FavoriteVideo{BVID: bvid, FavoritedAt: published}
					if err := persist(bvid, item, video); err != nil {
						return err
					}
				}
				if seasonalSubmission {
					if err := db.PrepareSubmissionSeasons(ctx, job, source.ID); err != nil {
						return err
					}
					for _, bvid := range slices.Sorted(maps.Keys(downloadAfterOrder)) {
						if err := db.QueueAutomaticPageDownloads(ctx, job, kind, source.ID, bvid); err != nil {
							return err
						}
					}
				}
				if err := progress(done, done); err != nil {
					return err
				}
				return db.FinishSourceScan(ctx, job, kind, source.ID, latest)
			}
			offset = folder.NextOffset
		}
		return errors.New("source scan exceeded 1000 pages")
	}
}

func sourceVideoKey(item bilibili.FavoriteVideo) string {
	if item.BVID == "" && item.ID > 0 {
		return "av" + strconv.FormatInt(item.ID, 10)
	}
	return item.BVID
}

func readSourceVideo(ctx context.Context, client *bilibili.Client, cred bilibili.Credential, id string) (bilibili.Video, error) {
	video, err := client.Video(ctx, cred, id)
	var upstream *bilibili.APIError
	if errors.As(err, &upstream) && upstream.Code == -404 {
		// Removed videos can remain in the upload list or selection.
		return bilibili.Video{}, nil
	}
	if err != nil {
		return bilibili.Video{}, fmt.Errorf("read source video: %w", err)
	}
	return video, nil
}

func sourcePager(ctx context.Context, client *bilibili.Client, credential bilibili.Credential, kind database.ScanSourceKind, source database.ScanSource, offset string, aggregation database.CollectionAggregation) (func(context.Context, int) (bilibili.FavoritePage, error), error) {
	switch kind {
	case database.CollectionKind:
		return client.CollectionPager(ctx, credential, source.Collection, aggregation.Enabled, aggregation.OldestFirst)
	case database.SubmissionKind:
		if source.Submission.UseDynamic {
			return client.SubmissionDynamicPager(ctx, credential, source.Submission.UID, offset)
		}
		return client.SubmissionPager(ctx, credential, source.Submission.UID)
	case database.WatchLaterKind:
		return func(ctx context.Context, _ int) (bilibili.FavoritePage, error) {
			videos, err := client.WatchLater(ctx, credential)
			return bilibili.FavoritePage{Videos: videos}, err
		}, nil
	default:
		return func(ctx context.Context, page int) (bilibili.FavoritePage, error) {
			return client.FavoriteVideos(ctx, credential, source.FID, page)
		}, nil
	}
}
