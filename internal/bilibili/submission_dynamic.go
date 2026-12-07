package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

// SubmissionDynamicPager follows the space feed's opaque offsets in order.
func (c *Client) SubmissionDynamicPager(ctx context.Context, cred Credential, uid int64, offset string) (func(context.Context, int) (FavoritePage, error), error) {
	if uid <= 0 {
		return nil, ErrInvalidID
	}
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{offset: true}
	return func(ctx context.Context, _ int) (FavoritePage, error) {
		page, next, err := c.submissionDynamicPage(ctx, cred, uid, key, offset)
		if err != nil {
			return FavoritePage{}, err
		}
		if page.More {
			if next == "" || seen[next] {
				return FavoritePage{}, ErrUpstream
			}
			seen[next] = true
			offset = next
			page.NextOffset = next
		}
		return page, nil
	}, nil
}

func (c *Client) submissionDynamicPage(ctx context.Context, cred Credential, uid int64, key, offset string) (FavoritePage, string, error) {
	var data struct {
		More   *bool  `json:"has_more"`
		Offset string `json:"offset"`
		Items  *[]struct {
			Type    string `json:"type"`
			Modules struct {
				Author struct {
					Published json.Number `json:"pub_ts"`
				} `json:"module_author"`
				Dynamic struct {
					Major struct {
						Archive struct {
							BVID     string          `json:"bvid"`
							Title    string          `json:"title"`
							Cover    string          `json:"cover"`
							Duration json.RawMessage `json:"duration"`
							Clock    json.RawMessage `json:"duration_text"`
						} `json:"archive"`
					} `json:"major"`
				} `json:"module_dynamic"`
			} `json:"modules"`
		} `json:"items"`
	}
	query := url.Values{"host_mid": {strconv.FormatInt(uid, 10)}, "offset": {offset}, "type": {"video"}}
	if err := c.get(ctx, "/x/polymer/web-dynamic/v1/feed/space", signWBI(query, key, time.Now()), cred, &data); err != nil {
		return FavoritePage{}, "", err
	}
	if data.More == nil || data.Items == nil {
		return FavoritePage{}, "", ErrUpstream
	}
	page := FavoritePage{More: *data.More}
	for _, item := range *data.Items {
		if item.Type != "DYNAMIC_TYPE_AV" {
			continue
		}
		archive := item.Modules.Dynamic.Major.Archive
		published, err := item.Modules.Author.Published.Int64()
		if err != nil || published <= 0 || !ValidBVID(archive.BVID) {
			return FavoritePage{}, "", ErrUpstream
		}
		duration := parseSourceDuration(archive.Duration)
		if duration <= 0 {
			duration = parseSourceDuration(archive.Clock)
		}
		page.Videos = append(page.Videos, FavoriteVideo{
			BVID: archive.BVID, Title: archive.Title, Cover: archive.Cover, Duration: duration,
			PublishedAt: published, CreatedAt: published, FavoritedAt: published,
		})
	}
	return page, data.Offset, nil
}
