package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type SubmissionVideo struct {
	BVID        string `json:"bvid"`
	Title       string `json:"title"`
	Cover       string `json:"cover"`
	PublishedAt string `json:"pubtime"`
	Duration    int    `json:"duration"`
	Views       int64  `json:"view"`
	Danmaku     int64  `json:"danmaku"`
	Description string `json:"description"`

	timestamp int64
	seasonID  string
}

func (c *Client) SubmissionVideos(ctx context.Context, cred Credential, uid int64, page, size int, keyword string) ([]SubmissionVideo, int64, error) {
	if uid <= 0 || page <= 0 || size <= 0 || size > 50 {
		return nil, 0, ErrInvalidID
	}
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return nil, 0, err
	}
	return c.submissionVideos(ctx, cred, key, uid, page, size, keyword)
}

func (c *Client) SubmissionPager(ctx context.Context, cred Credential, uid int64) (func(context.Context, int) (FavoritePage, error), error) {
	if uid <= 0 {
		return nil, ErrInvalidID
	}
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, page int) (FavoritePage, error) {
		const size = 30
		items, total, err := c.submissionVideos(ctx, cred, key, uid, page, size, "")
		if err != nil {
			return FavoritePage{}, err
		}
		more := total > 0 && int64(page) <= (total-1)/size
		if len(items) == 0 && more {
			return FavoritePage{}, ErrUpstream
		}
		out := FavoritePage{More: more, Videos: make([]FavoriteVideo, 0, len(items))}
		for _, item := range items {
			out.Videos = append(out.Videos, FavoriteVideo{
				BVID: item.BVID, Title: item.Title, Cover: item.Cover, Duration: item.Duration,
				PublishedAt: item.timestamp, CreatedAt: item.timestamp, FavoritedAt: item.timestamp, SeasonID: item.seasonID,
			})
		}
		return out, nil
	}, nil
}

func (c *Client) submissionVideos(ctx context.Context, cred Credential, key string, uid int64, page, size int, keyword string) ([]SubmissionVideo, int64, error) {
	query := url.Values{
		"mid": {strconv.FormatInt(uid, 10)}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(size)},
		"order": {"pubdate"}, "order_avoided": {"true"}, "platform": {"web"}, "web_location": {"1550101"},
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		query.Set("keyword", keyword)
	}
	var data struct {
		Page struct {
			Count *int64 `json:"count"`
		} `json:"page"`
		List *struct {
			Videos []struct {
				BVID        string          `json:"bvid"`
				Title       string          `json:"title"`
				Cover       string          `json:"pic"`
				Timestamp   int64           `json:"created"`
				Duration    json.RawMessage `json:"length"`
				Views       json.RawMessage `json:"play"`
				Danmaku     json.RawMessage `json:"video_review"`
				Description string          `json:"description"`
				SeasonID    json.RawMessage `json:"season_id"`
			} `json:"vlist"`
		} `json:"list"`
	}
	if err := c.get(ctx, "/x/space/wbi/arc/search", signWBI(query, key, time.Now()), cred, &data); err != nil {
		return nil, 0, err
	}
	if data.Page.Count == nil || *data.Page.Count < 0 || data.List == nil {
		return nil, 0, ErrUpstream
	}
	out := make([]SubmissionVideo, 0, len(data.List.Videos))
	beijing := time.FixedZone("UTC+8", 8*60*60)
	for _, item := range data.List.Videos {
		if !ValidBVID(item.BVID) {
			continue
		}
		var views, danmaku int64
		_ = json.Unmarshal(item.Views, &views)
		_ = json.Unmarshal(item.Danmaku, &danmaku)
		out = append(out, SubmissionVideo{
			BVID: item.BVID, Title: item.Title, Cover: item.Cover,
			PublishedAt: time.Unix(item.Timestamp, 0).In(beijing).Format(time.DateTime),
			Duration:    parseSourceDuration(item.Duration), Views: views, Danmaku: danmaku,
			Description: item.Description, timestamp: item.Timestamp, seasonID: submissionSeasonID(item.SeasonID),
		})
	}
	return out, *data.Page.Count, nil
}
