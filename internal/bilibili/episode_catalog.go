package bilibili

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type BangumiSeason struct {
	ID           string `json:"season_id"`
	SeasonTitle  string `json:"season_title"`
	FullTitle    string `json:"full_title,omitempty"`
	MediaID      string `json:"media_id,omitempty"`
	Cover        string `json:"cover,omitempty"`
	EpisodeCount *int   `json:"episode_count,omitempty"`
	Description  string `json:"description,omitempty"`
}

type bangumiSeasonSummary struct {
	SeasonID    json.Number `json:"season_id"`
	MediaID     json.Number `json:"media_id"`
	SeasonTitle string      `json:"season_title"`
	Cover       string      `json:"cover"`
}

type bangumiSeasonDetail struct {
	bangumiSeasonSummary
	Title       string                 `json:"title"`
	Description string                 `json:"evaluate"`
	Episodes    *[]json.RawMessage     `json:"episodes"`
	Seasons     []bangumiSeasonSummary `json:"seasons"`
}

func (c *Client) bangumiSeason(ctx context.Context, id string) (bangumiSeasonDetail, error) {
	var detail bangumiSeasonDetail
	err := c.getField(ctx, "/pgc/view/web/season", url.Values{"season_id": {id}}, Credential{}, "result", &detail)
	if err == nil && positiveNumericID(detail.SeasonID.String()) != id {
		err = ErrUpstream
	}
	if err == nil && detail.Title != "" {
		c.rememberBangumiTitle(bangumiTitleKey{season: id}, detail.Title)
	}
	return detail, err
}

func (c *Client) BangumiSeasons(ctx context.Context, rawID string) ([]BangumiSeason, error) {
	id := positiveNumericID(rawID)
	if id == "" {
		return nil, ErrInvalidID
	}
	current, err := c.bangumiSeason(ctx, id)
	if err != nil {
		return nil, err
	}
	seasons := make([]BangumiSeason, 0, len(current.Seasons)+1)
	seen := make(map[string]bool)
	restricted := false
	for _, entry := range append(current.Seasons, current.bangumiSeasonSummary) {
		sid := positiveNumericID(entry.SeasonID.String())
		if sid == "" || seen[sid] {
			continue
		}
		seen[sid] = true
		result := BangumiSeason{ID: sid, SeasonTitle: entry.SeasonTitle, MediaID: positiveNumericID(entry.MediaID.String()), Cover: entry.Cover}
		var detail bangumiSeasonDetail
		switch {
		case sid == id:
			detail = current
		case !restricted:
			var resultDetail bangumiSeasonDetail
			resultDetail, err = c.bangumiSeason(ctx, sid)
			if err == nil {
				detail = resultDetail
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			restricted = errors.Is(err, ErrRestricted)
		}
		if detail.SeasonID != "" {
			result.FullTitle, result.Description = detail.Title, detail.Description
			result.SeasonTitle = firstNonEmpty(result.SeasonTitle, detail.SeasonTitle, detail.Title)
			result.MediaID = firstNonEmpty(result.MediaID, positiveNumericID(detail.MediaID.String()))
			result.Cover = firstNonEmpty(result.Cover, detail.Cover)
			if detail.Episodes != nil {
				count := len(*detail.Episodes)
				result.EpisodeCount = &count
			}
		}
		seasons = append(seasons, result)
	}
	return seasons, nil
}

type PugvCourse struct {
	ID           string `json:"season_id"`
	Title        string `json:"title"`
	Cover        string `json:"cover,omitempty"`
	EpisodeCount *int   `json:"episode_count,omitempty"`
	Status       string `json:"status,omitempty"`
	Subtitle     string `json:"subtitle,omitempty"`
}

func (c *Client) PugvCourses(ctx context.Context, rawUID string) ([]PugvCourse, error) {
	uid := positiveNumericID(rawUID)
	if uid == "" {
		return nil, ErrInvalidID
	}
	courses := []PugvCourse{}
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		query := url.Values{"mid": {uid}, "pn": {strconv.Itoa(page)}, "ps": {"30"}}
		var data struct {
			Items []struct {
				ID                             json.Number `json:"season_id"`
				Title, Cover, Status, Subtitle string
				EpisodeCount                   *int `json:"ep_count"`
			} `json:"items"`
			Page struct {
				Next bool `json:"next"`
			} `json:"page"`
		}
		if err := c.get(ctx, "/pugv/app/web/season/page", query, Credential{}, &data); err != nil {
			return nil, err
		}
		before := len(courses)
		for _, item := range data.Items {
			id := positiveNumericID(item.ID.String())
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			courses = append(courses, PugvCourse{ID: id, Title: item.Title, Cover: item.Cover, EpisodeCount: item.EpisodeCount, Status: item.Status, Subtitle: item.Subtitle})
		}
		if !data.Page.Next {
			return courses, nil
		}
		if len(courses) == before {
			return nil, ErrUpstream
		}
	}
}

func positiveNumericID(raw string) string {
	if raw == "" || raw[0] < '0' || raw[0] > '9' {
		return ""
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

type Episode struct {
	ID          string
	BVID        string
	CID         int64
	Title       string
	Cover       string
	Description string
	UpperName   string
	Published   int64
	Duration    int64
	Season      int
	SeasonID    string
	Number      int
	Preview     bool
}

func (c *Client) ResolveBangumiEpisode(ctx context.Context, rawID string) (string, error) {
	detail, err := c.bangumiSeasonForEpisode(ctx, rawID)
	return positiveNumericID(detail.SeasonID.String()), err
}

func (c *Client) bangumiSeasonForEpisode(ctx context.Context, rawID string) (bangumiSeasonDetail, error) {
	var detail bangumiSeasonDetail
	id := positiveNumericID(rawID)
	if id == "" {
		return detail, ErrInvalidID
	}
	if err := c.getField(ctx, "/pgc/view/web/season", url.Values{"ep_id": {id}}, Credential{}, "result", &detail); err != nil {
		return bangumiSeasonDetail{}, err
	}
	season := positiveNumericID(detail.SeasonID.String())
	if season == "" {
		return bangumiSeasonDetail{}, ErrUpstream
	}
	if detail.Title != "" {
		c.rememberBangumiTitle(bangumiTitleKey{season: season}, detail.Title)
		c.rememberBangumiTitle(bangumiTitleKey{episode: id}, detail.Title)
	}
	return detail, nil
}

func (c *Client) BangumiEpisodes(ctx context.Context, anchor string, selected []string, all bool) ([]Episode, error) {
	if episode, ok := strings.CutPrefix(anchor, "ep"); ok {
		var err error
		anchor, err = c.ResolveBangumiEpisode(ctx, episode)
		if err != nil {
			return nil, err
		}
	}
	anchor = positiveNumericID(anchor)
	var initial *bangumiSeasonDetail
	ids := append([]string(nil), selected...)
	if all {
		if anchor == "" {
			return nil, ErrInvalidID
		}
		detail, err := c.bangumiSeason(ctx, anchor)
		if err != nil {
			return nil, err
		}
		initial = &detail
		for _, season := range detail.Seasons {
			ids = append(ids, season.SeasonID.String())
		}
		ids = append(ids, anchor)
	} else if len(ids) == 0 {
		ids = []string{anchor}
	}
	results := []Episode{}
	seen := make(map[string]bool)
	for _, sid := range ids {
		sid = positiveNumericID(sid)
		if sid == "" {
			return nil, ErrInvalidID
		}
		if seen[sid] {
			continue
		}
		seen[sid] = true
		var detail bangumiSeasonDetail
		if initial != nil && sid == anchor {
			detail = *initial
		} else {
			var err error
			detail, err = c.bangumiSeason(ctx, sid)
			if err != nil {
				return nil, err
			}
		}
		if detail.Episodes == nil {
			return nil, ErrUpstream
		}
		season := 1
		for index, relative := range detail.Seasons {
			if positiveNumericID(relative.SeasonID.String()) == sid {
				season = index + 1
				break
			}
		}
		start := len(results)
		for _, raw := range *detail.Episodes {
			var ep struct {
				ID                 json.Number `json:"id"`
				AID                json.Number `json:"aid"`
				CID                int64       `json:"cid"`
				BVID, Title, Cover string
				ShowTitle          string          `json:"show_title"`
				LongTitle          string          `json:"long_title"`
				Published          int64           `json:"pub_time"`
				Duration           int64           `json:"duration"`
				SectionType        json.RawMessage `json:"section_type"`
			}
			if json.Unmarshal(raw, &ep) != nil {
				return nil, ErrUpstream
			}
			id := positiveNumericID(ep.ID.String())
			key := "ep" + id
			if id == "" || ep.CID <= 0 || seen[key] {
				continue
			}
			if !ValidBVID(ep.BVID) {
				aid := positiveNumericID(ep.AID.String())
				if aid == "" {
					continue
				}
				ep.BVID = "av" + aid
			}
			title := firstNonEmpty(ep.ShowTitle, strings.TrimSpace(ep.Title+" "+ep.LongTitle), detail.Title, key)
			number, err := strconv.ParseInt(ep.Title, 10, 32)
			if err != nil {
				number = 0
			}
			results = append(results, Episode{ID: id, BVID: ep.BVID, CID: ep.CID, Title: title,
				Cover: firstNonEmpty(ep.Cover, detail.Cover), Description: detail.Description, Published: ep.Published,
				Duration: max(0, ep.Duration/1000), Season: season, SeasonID: sid, Number: int(max(0, number)),
				Preview: string(ep.SectionType) == "1"})
			seen[key] = true
		}
		assignSpecialEpisodeNumbers(results[start:])
	}
	return results, nil
}

func assignSpecialEpisodeNumbers(episodes []Episode) {
	var last int
	var specials []*Episode
	for i := range episodes {
		ep := &episodes[i]
		last = max(last, ep.Number)
		if ep.Number == 0 {
			specials = append(specials, ep)
		}
	}
	slices.SortStableFunc(specials, func(a, b *Episode) int {
		return cmp.Compare(a.Published, b.Published)
	})
	for i, ep := range specials {
		ep.Number = last + i + 1
	}
}
