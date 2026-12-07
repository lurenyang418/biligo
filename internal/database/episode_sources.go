package database

import (
	"context"
	"encoding/json"
)

type BangumiSourceChoice struct {
	ID                 int32   `json:"id"`
	Name               string  `json:"name"`
	Path               string  `json:"path"`
	SeasonID           *string `json:"season_id"`
	MediaID            *string `json:"media_id"`
	DownloadAllSeasons bool    `json:"download_all_seasons"`
	SelectedCount      int     `json:"selected_seasons_count"`
}

func (db *DB) BangumiSourceChoices(ctx context.Context) ([]BangumiSourceChoice, error) {
	choices := []BangumiSourceChoice{}
	exists, err := db.HasTable(ctx, "video_source")
	if err != nil || !exists {
		return choices, err
	}
	rows, err := db.SQL.QueryContext(ctx, `SELECT id,name,path,season_id,media_id,COALESCE(download_all_seasons,0),selected_seasons
		FROM video_source WHERE type=1 AND enabled=1 ORDER BY created_at DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var choice BangumiSourceChoice
		var selected []byte
		if err := rows.Scan(&choice.ID, &choice.Name, &choice.Path, &choice.SeasonID, &choice.MediaID,
			&choice.DownloadAllSeasons, &selected); err != nil {
			return nil, err
		}
		if !choice.DownloadAllSeasons {
			var ids []string
			if json.Unmarshal(selected, &ids) == nil {
				choice.SelectedCount = len(ids)
			}
		}
		choices = append(choices, choice)
	}
	return choices, rows.Err()
}
