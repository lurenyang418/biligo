package bilibili

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

type bangumiTitleKey struct {
	season, episode string
}

type bangumiTitleEntry struct {
	title string
	until time.Time
}

type bangumiTitleCache struct {
	mu      sync.Mutex
	entries map[bangumiTitleKey]bangumiTitleEntry
}

func (c *Client) rememberBangumiTitle(key bangumiTitleKey, title string) {
	cache := &c.bangumiTitles
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := time.Now()
	ttl := 24 * time.Hour
	if title == "" {
		// Keep live video snapshots from retrying a failed lookup every second.
		if previous := cache.entries[key]; previous.title != "" && previous.until.After(now) {
			return
		}
		ttl = 30 * time.Second
	}
	if cache.entries == nil {
		cache.entries = make(map[bangumiTitleKey]bangumiTitleEntry)
	}
	if len(cache.entries) >= 4096 {
		for expired, entry := range cache.entries {
			if !entry.until.After(now) {
				delete(cache.entries, expired)
			}
		}
		if len(cache.entries) >= 4096 {
			for old := range cache.entries {
				delete(cache.entries, old)
				break
			}
		}
	}
	cache.entries[key] = bangumiTitleEntry{title, now.Add(ttl)}
}

// BangumiTitle resolves the exact season, falling back to the episode ID for
// catalog rows created before the season ID was recorded.
func (c *Client) BangumiTitle(ctx context.Context, rawSeason, rawEpisode string) string {
	key := bangumiTitleKey{season: positiveNumericID(rawSeason)}
	if key.season == "" {
		key.episode = positiveNumericID(strings.TrimPrefix(rawEpisode, "ep"))
		if key.episode == "" {
			return ""
		}
	}
	cache := &c.bangumiTitles
	cache.mu.Lock()
	entry := cache.entries[key]
	cache.mu.Unlock()
	if entry.until.After(time.Now()) {
		return entry.title
	}
	if ctx.Err() != nil {
		return ""
	}
	var detail bangumiSeasonDetail
	var err error
	if key.season != "" {
		detail, err = c.bangumiSeason(ctx, key.season)
	} else {
		detail, err = c.bangumiSeasonForEpisode(ctx, key.episode)
	}
	if detail.Title == "" || err != nil {
		if !errors.Is(err, context.Canceled) {
			c.rememberBangumiTitle(key, "")
		}
		return ""
	}
	return detail.Title
}
