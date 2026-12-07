package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

func (c *Client) PugvEpisodes(ctx context.Context, cred Credential, season, episode string) ([]Episode, error) {
	query := url.Values{}
	if season != "" {
		id := positiveNumericID(season)
		if id == "" {
			return nil, ErrInvalidID
		}
		query.Set("season_id", id)
	} else {
		id := positiveNumericID(episode)
		if id == "" {
			return nil, ErrInvalidID
		}
		query.Set("ep_id", id)
	}
	var data struct {
		ID                     json.Number `json:"season_id"`
		Title, Cover, Subtitle string
		Brief                  struct{ Content string } `json:"brief"`
		Lecturer               struct{ Uname string }   `json:"up_info"`
		Cooperators            []struct{ Uname string }
		Episodes               *[]struct {
			ID        json.Number
			AID       json.Number
			CID       int64
			Title     string
			Cover     string
			Published int64 `json:"release_date"`
			Duration  int64
		}
	}
	if err := c.get(ctx, "/pugv/view/web/season", query, cred, &data); err != nil {
		return nil, err
	}
	gotID := positiveNumericID(data.ID.String())
	if gotID == "" || season != "" && gotID != query.Get("season_id") {
		return nil, ErrUpstream
	}
	// Some older subscriptions store only an episode ID.
	if season == "" && data.Episodes == nil {
		return c.PugvEpisodes(ctx, cred, gotID, "")
	}
	if data.Episodes == nil {
		return nil, ErrUpstream
	}
	upperName := data.Lecturer.Uname
	if upperName == "" && len(data.Cooperators) > 0 {
		upperName = data.Cooperators[0].Uname
	}
	seen := make(map[string]bool, len(*data.Episodes))
	episodes := make([]Episode, 0, len(*data.Episodes))
	now := time.Now().Unix()
	for _, row := range *data.Episodes {
		id, aid := positiveNumericID(row.ID.String()), positiveNumericID(row.AID.String())
		if row.Published <= 0 || row.Published > now || id == "" || aid == "" || row.CID <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		episodes = append(episodes, Episode{
			ID: id, BVID: "av" + aid, CID: row.CID, Title: firstNonEmpty(row.Title, data.Title, "课时 "+id),
			Cover: firstNonEmpty(row.Cover, data.Cover), Description: firstNonEmpty(strings.TrimSpace(data.Brief.Content), data.Subtitle),
			UpperName: upperName, Published: row.Published, Duration: max(0, row.Duration),
		})
	}
	return episodes, nil
}
