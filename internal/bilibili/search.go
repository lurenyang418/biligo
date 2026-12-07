package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"
)

type SearchItem struct {
	Kind        string `json:"result_type"`
	Title       string `json:"title"`
	Author      string `json:"author"`
	Cover       string `json:"cover"`
	Description string `json:"description"`
	BVID        string `json:"bvid,omitempty"`
	AID         int64  `json:"aid,omitempty"`
	MID         int64  `json:"mid,omitempty"`
	SeasonID    string `json:"season_id,omitempty"`
	MediaID     string `json:"media_id,omitempty"`
	Duration    string `json:"duration,omitempty"`
	Pubdate     *int64 `json:"pubdate,omitempty"`
	Play        *int64 `json:"play,omitempty"`
	Danmaku     *int64 `json:"danmaku,omitempty"`
	Follower    *int64 `json:"follower,omitempty"`
}

type SearchPage struct {
	Items []SearchItem `json:"results"`
	Total int64        `json:"total"`
	Pages int64        `json:"num_pages"`
}

type searchWireItem struct {
	Title, Author, Pic, Description, Duration, BVID string
	MID, AID                                        json.Number
	Pubdate, Play                                   *int64
	Uname, Upic, Usign, Cover, Desc, Staff          string
	Fans                                            *int64
	Danmaku                                         *int64      `json:"video_review"`
	SeasonID                                        json.Number `json:"season_id"`
	MediaID                                         json.Number `json:"media_id"`
}

func (c *Client) Search(ctx context.Context, keyword, kind string, page, size int) (SearchPage, error) {
	if page <= 0 || size <= 0 {
		return SearchPage{}, ErrInvalidID
	}
	query := url.Values{"keyword": {keyword}, "search_type": {kind}, "page": {strconv.Itoa(page)},
		"page_size": {strconv.Itoa(size)}, "order": {"totalrank"}, "duration": {"0"}, "tids": {"0"}}
	type typedResponse struct {
		Results []json.RawMessage `json:"result"`
		Total   int64             `json:"numResults"`
		Pages   int64             `json:"numPages"`
	}
	var data typedResponse
	anonymous := Credential{}
	err := c.get(ctx, "/x/web-interface/search/type", query, anonymous, &data)
	if err == nil {
		return parseSearchPage(kind, size, data.Results, data.Total, data.Pages), nil
	}
	if errors.Is(err, ErrRestricted) || ctx.Err() != nil {
		return SearchPage{}, err
	}
	key, keyErr := c.wbiKey(ctx, anonymous)
	if keyErr == nil {
		data = typedResponse{}
		err = c.get(ctx, "/x/web-interface/wbi/search/type", signWBI(query, key, time.Now()), anonymous, &data)
		if err == nil {
			return parseSearchPage(kind, size, data.Results, data.Total, data.Pages), nil
		}
		if errors.Is(err, ErrRestricted) || ctx.Err() != nil {
			return SearchPage{}, err
		}
	} else if errors.Is(keyErr, ErrRestricted) || ctx.Err() != nil {
		return SearchPage{}, keyErr
	}
	var combined struct {
		Results []struct {
			Kind  string            `json:"result_type"`
			Items []json.RawMessage `json:"data"`
		} `json:"result"`
		Pages int64 `json:"numPages"`
		Info  map[string]struct {
			Count int64 `json:"numResults"`
			Total int64 `json:"total"`
			Pages int64 `json:"pages"`
		} `json:"pageinfo"`
	}
	query.Del("search_type")
	if err := c.get(ctx, "/x/web-interface/search/all/v2", query, anonymous, &combined); err != nil {
		return SearchPage{}, err
	}
	var items []json.RawMessage
	for _, group := range combined.Results {
		if group.Kind == kind {
			items = group.Items
			break
		}
	}
	info := combined.Info[kind]
	pages := info.Pages
	if pages <= 0 {
		pages = combined.Pages
	}
	return parseSearchPage(kind, size, items, max(info.Count, info.Total), pages), nil
}

func parseSearchPage(kind string, size int, results []json.RawMessage, total, pages int64) SearchPage {
	out := SearchPage{Items: make([]SearchItem, 0, len(results)), Total: max(0, total)}
	if pages <= 0 && total > 0 {
		pages = (total-1)/int64(size) + 1
	}
	out.Pages = max(1, pages)
	for _, raw := range results {
		var item searchWireItem
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		mid, _ := item.MID.Int64()
		aid, _ := item.AID.Int64()
		result := SearchItem{Kind: kind, Title: item.Title, Author: item.Author, Cover: item.Pic, Description: item.Description}
		switch kind {
		case "video":
			result.BVID, result.AID, result.MID, result.Duration = item.BVID, aid, mid, item.Duration
			result.Pubdate, result.Play, result.Danmaku = item.Pubdate, item.Play, item.Danmaku
		case "bili_user":
			result.Title, result.Author, result.Cover, result.Description = item.Uname, item.Uname, item.Upic, item.Usign
			result.MID, result.Follower = mid, item.Fans
		default:
			result.Author, result.Cover, result.Description = item.Staff, item.Cover, item.Desc
			result.SeasonID, result.MediaID = item.SeasonID.String(), item.MediaID.String()
		}
		if result.Title != "" {
			out.Items = append(out.Items, result)
		}
	}
	return out
}
