package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

type CollectionType int

const (
	CollectionSeries CollectionType = 1
	CollectionSeason CollectionType = 2
)

type CollectionRef struct {
	MID  int64
	SID  int64
	Type CollectionType
}

func (r CollectionRef) Valid() bool {
	return r.MID > 0 && r.SID > 0 && (r.Type == CollectionSeries || r.Type == CollectionSeason)
}

// CollectionPager keeps the signing key for a single scan.
func (c *Client) CollectionPager(ctx context.Context, cred Credential, ref CollectionRef, episodeOrder, oldestFirst bool) (func(context.Context, int) (FavoritePage, error), error) {
	if !ref.Valid() {
		return nil, ErrInvalidID
	}
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, page int) (FavoritePage, error) {
		return c.collectionVideos(ctx, cred, ref, key, page, episodeOrder, oldestFirst)
	}, nil
}

func (c *Client) collectionVideos(ctx context.Context, cred Credential, ref CollectionRef, key string, page int, episodeOrder, oldestFirst bool) (FavoritePage, error) {
	query := url.Values{"mid": {strconv.FormatInt(ref.MID, 10)}}
	sid := strconv.FormatInt(ref.SID, 10)
	number := strconv.Itoa(page)
	address := "/x/polymer/web-space/seasons_archives_list"
	if ref.Type == CollectionSeries {
		address = "/x/series/archives"
		query.Set("series_id", sid)
		query.Set("only_normal", "true")
		query.Set("sort", "desc")
		if episodeOrder {
			query.Set("sort", "asc")
		}
		query.Set("pn", number)
		query.Set("ps", "30")
	} else {
		query.Set("season_id", sid)
		query.Set("page_num", number)
		query.Set("page_size", "30")
		if episodeOrder && !oldestFirst {
			query.Set("sort_reverse", "false")
		}
	}
	var data struct {
		Archives []struct {
			BVID        string          `json:"bvid"`
			ID          int64           `json:"aid"`
			Title       string          `json:"title"`
			Duration    json.RawMessage `json:"duration"`
			PublishedAt int64           `json:"pubdate"`
			CreatedAt   int64           `json:"ctime"`
		} `json:"archives"`
		Page struct {
			SeriesPage int64  `json:"num"`
			SeriesSize int64  `json:"size"`
			SeasonPage int64  `json:"page_num"`
			SeasonSize int64  `json:"page_size"`
			Total      *int64 `json:"total"`
		} `json:"page"`
	}
	if err := c.get(ctx, address, signWBI(query, key, time.Now()), cred, &data); err != nil {
		return FavoritePage{}, err
	}
	current, size := data.Page.SeasonPage, data.Page.SeasonSize
	if ref.Type == CollectionSeries {
		current, size = data.Page.SeriesPage, data.Page.SeriesSize
	}
	if data.Page.Total == nil || *data.Page.Total < 0 || current != int64(page) || size <= 0 {
		return FavoritePage{}, ErrUpstream
	}
	// Compare without multiplying values supplied by the upstream server.
	more := *data.Page.Total > 0 && current <= (*data.Page.Total-1)/size
	if len(data.Archives) == 0 && more {
		return FavoritePage{}, ErrUpstream
	}
	result := FavoritePage{More: more, Videos: make([]FavoriteVideo, 0, len(data.Archives))}
	for _, archive := range data.Archives {
		if archive.BVID == "" && archive.ID <= 0 {
			return FavoritePage{}, ErrUpstream
		}
		result.Videos = append(result.Videos, FavoriteVideo{
			BVID: archive.BVID, ID: archive.ID, Title: archive.Title,
			Duration: parseSourceDuration(archive.Duration), PublishedAt: archive.PublishedAt,
			CreatedAt: archive.CreatedAt, FavoritedAt: archive.PublishedAt,
		})
	}
	return result, nil
}
