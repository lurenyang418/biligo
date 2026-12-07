package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

type UserCollection struct {
	Type        string `json:"collection_type"`
	SID         string `json:"sid"`
	Name        string `json:"name"`
	Cover       string `json:"cover"`
	Description string `json:"description"`
	Total       int64  `json:"total"`
	PublishedAt *int64 `json:"ptime,omitempty"`
	MID         int64  `json:"mid"`
}

type collectionListItem struct {
	Cover string `json:"cover"`
	Meta  struct {
		SeasonID    json.Number `json:"season_id"`
		SeriesID    json.Number `json:"series_id"`
		Name        string      `json:"name"`
		Cover       string      `json:"cover"`
		Square      string      `json:"square_cover"`
		Horizontal  string      `json:"horizontal_cover"`
		Description string      `json:"description"`
		Total       int64       `json:"total"`
		PublishedAt *int64      `json:"ptime"`
		ModifiedAt  *int64      `json:"mtime"`
	} `json:"meta"`
}

func (c *Client) UserCollections(ctx context.Context, cred Credential, mid int64, size int) ([]UserCollection, int, error) {
	if mid <= 0 {
		return nil, 0, ErrInvalidID
	}
	size = min(max(size, 1), 30)
	result := []UserCollection{}
	seen := make(map[string]bool)
	total := 0
	for page := 1; page <= 100; page++ {
		query := url.Values{
			"mid": {strconv.FormatInt(mid, 10)}, "page_num": {strconv.Itoa(page)},
			"page_size": {strconv.Itoa(size)}, "web_location": {"333.1387"},
		}
		var data struct {
			Page struct {
				Total *int `json:"total"`
			} `json:"page"`
			Items *struct {
				Seasons []collectionListItem `json:"seasons_list"`
				Series  []collectionListItem `json:"series_list"`
			} `json:"items_lists"`
		}
		if err := c.get(ctx, "/x/polymer/web-space/seasons_series_list", query, cred, &data); err != nil {
			return nil, 0, err
		}
		if data.Items == nil {
			return nil, 0, ErrUpstream
		}
		rawCount := len(data.Items.Seasons) + len(data.Items.Series)
		for _, group := range []struct {
			kind  string
			items []collectionListItem
		}{{"season", data.Items.Seasons}, {"series", data.Items.Series}} {
			for _, item := range group.items {
				id, published := item.Meta.SeasonID, item.Meta.PublishedAt
				if group.kind == "series" {
					id, published = item.Meta.SeriesID, item.Meta.ModifiedAt
				}
				numericID, err := id.Int64()
				if err != nil || numericID <= 0 {
					return nil, 0, ErrUpstream
				}
				sid := strconv.FormatInt(numericID, 10)
				key := group.kind + ":" + sid
				if seen[key] {
					continue
				}
				seen[key] = true
				cover := firstNonEmpty(item.Cover, item.Meta.Cover, item.Meta.Square, item.Meta.Horizontal)
				result = append(result, UserCollection{Type: group.kind, SID: sid, Name: item.Meta.Name,
					Cover: cover, Description: item.Meta.Description, Total: item.Meta.Total, PublishedAt: published, MID: mid})
			}
		}
		if data.Page.Total != nil {
			total = *data.Page.Total
		}
		if rawCount == 0 || total > 0 && page*size >= total || data.Page.Total == nil && rawCount < size {
			return result, max(total, len(result)), nil
		}
	}
	return nil, 0, ErrUpstream
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

type SubscribedCollection struct {
	Type        string `json:"collection_type"`
	SID         string `json:"sid"`
	Name        string `json:"name"`
	Cover       string `json:"cover"`
	Description string `json:"description"`
	Total       int64  `json:"total"`
	Uploader    string `json:"up_name"`
	MID         int64  `json:"up_mid"`
}

func (c *Client) SubscribedCollections(ctx context.Context, cred Credential) ([]SubscribedCollection, error) {
	if !cred.Complete() {
		return nil, ErrCredential
	}
	uid, err := strconv.ParseInt(cred.DedeUserID, 10, 64)
	if err != nil || uid <= 0 {
		return nil, ErrCredential
	}
	result := []SubscribedCollection{}
	seen := make(map[string]bool)
	const size = 20
	for page := 1; page <= 100; page++ {
		query := url.Values{"up_mid": {strconv.FormatInt(uid, 10)}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(size)}, "platform": {"web"}}
		var data struct {
			More *bool `json:"has_more"`
			List []struct {
				ID          int64  `json:"id"`
				Type        int    `json:"type"`
				Title       string `json:"title"`
				Cover       string `json:"cover"`
				Description string `json:"intro"`
				Count       int64  `json:"media_count"`
				Owner       struct {
					ID   int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"upper"`
			} `json:"list"`
		}
		if err := c.get(ctx, "/x/v3/fav/folder/collected/list", query, cred, &data); err != nil {
			return nil, err
		}
		for _, item := range data.List {
			var kind string
			switch item.Type {
			case 11:
				kind = "favorite"
			case 21:
				kind = "season"
			default:
				continue
			}
			if item.ID <= 0 || item.Owner.ID <= 0 {
				return nil, ErrUpstream
			}
			sid := strconv.FormatInt(item.ID, 10)
			key := kind + ":" + sid
			if !seen[key] {
				seen[key] = true
				result = append(result, SubscribedCollection{Type: kind, SID: sid, Name: item.Title,
					Cover: item.Cover, Description: item.Description, Total: item.Count, Uploader: item.Owner.Name, MID: item.Owner.ID})
			}
		}
		if data.More != nil && !*data.More || data.More == nil && len(data.List) < size {
			return result, nil
		}
		if len(data.List) == 0 {
			return nil, ErrUpstream
		}
	}
	return nil, ErrUpstream
}
