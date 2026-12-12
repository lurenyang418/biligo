package database

import "context"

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
	exists, err := db.HasTable(ctx, "source")
	if err != nil || !exists {
		return choices, err
	}
	rows, err := db.SQL.QueryContext(ctx, `SELECT id, name, path, meta_json
		FROM source WHERE kind=? AND enabled=1 ORDER BY created_at DESC, id DESC`, string(BangumiKind))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var choice BangumiSourceChoice
		var metaRaw []byte
		if err := rows.Scan(&choice.ID, &choice.Name, &choice.Path, &metaRaw); err != nil {
			return nil, err
		}
		meta := decodeSourceMeta(metaRaw)
		choice.SeasonID = meta.SeasonID
		choice.MediaID = meta.MediaID
		if meta.DownloadAllSeasons != nil {
			choice.DownloadAllSeasons = *meta.DownloadAllSeasons
		}
		if !choice.DownloadAllSeasons {
			choice.SelectedCount = len(meta.SelectedSeasons)
		}
		choices = append(choices, choice)
	}
	return choices, rows.Err()
}
