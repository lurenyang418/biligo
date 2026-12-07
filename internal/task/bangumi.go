package task

import (
	"context"
	"encoding/json"
	"slices"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func BangumiSyncHandler(db *database.DB, client *bilibili.Client, autoDownload bool) Handler {
	return episodeSyncHandler(db, database.BangumiKind, autoDownload, func(ctx context.Context, source database.EpisodeSourceOptions) ([]bilibili.Episode, error) {
		skipPreview, err := db.SkipBangumiPreview(ctx)
		if err != nil {
			return nil, err
		}
		episodes, err := client.BangumiEpisodes(ctx, source.SeasonID, source.Selected, source.All)
		if err == nil && skipPreview {
			episodes = slices.DeleteFunc(episodes, func(episode bilibili.Episode) bool { return episode.Preview })
		}
		return episodes, err
	})
}

func PugvSyncHandler(db *database.DB, client *bilibili.Client, autoDownload bool) Handler {
	return episodeSyncHandler(db, database.PugvKind, autoDownload, func(ctx context.Context, source database.EpisodeSourceOptions) ([]bilibili.Episode, error) {
		credential, err := db.Credential(ctx)
		if err != nil {
			return nil, err
		}
		var episode string
		if source.EpisodeID != nil {
			episode = *source.EpisodeID
		}
		return client.PugvEpisodes(ctx, credential, source.SeasonID, episode)
	})
}

func episodeSyncHandler(db *database.DB, kind database.ScanSourceKind, autoDownload bool,
	list func(context.Context, database.EpisodeSourceOptions) ([]bilibili.Episode, error),
) Handler {
	return func(ctx context.Context, job database.Task, progress func(int64, int64) error) error {
		var payload database.ScanSourcePayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return err
		}
		source, enabled, err := db.EpisodeScanSource(ctx, kind, payload.SourceID)
		if err != nil || !enabled {
			return err
		}
		policy, err := db.ReadSourcePolicy(ctx, kind, payload.SourceID)
		if err != nil {
			return err
		}
		match, err := policy.Matcher()
		if err != nil {
			return err
		}
		episodes, err := list(ctx, source)
		if err != nil {
			return err
		}
		total := int64(len(episodes))
		if err := progress(0, total); err != nil {
			return err
		}
		var latest int64
		for index, ep := range episodes {
			if match.Allows(ep.Title, int(ep.Duration), ep.Published) {
				if err := db.SaveEpisode(ctx, job, kind, payload.SourceID, ep); err != nil {
					return err
				}
				if autoDownload {
					if err := db.QueueAutomaticPageDownloads(ctx, job, kind, payload.SourceID, ep.ID); err != nil {
						return err
					}
				}
				latest = max(latest, ep.Published)
			}
			if err := progress(int64(index)+1, total); err != nil {
				return err
			}
		}
		return db.FinishSourceScan(ctx, job, kind, payload.SourceID, latest)
	}
}
