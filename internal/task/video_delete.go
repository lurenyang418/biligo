package task

import (
	"context"
	"encoding/json"
	"log/slog"

	"biligo/internal/database"
)

func VideoDeleteHandler(db *database.DB, mediaDir string) Handler {
	return func(ctx context.Context, job database.Task, _ func(int64, int64) error) error {
		var payload database.DeleteVideoPayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return err
		}
		if err := db.MarkVideoForDeletion(ctx, job, payload.VideoID); err != nil {
			return err
		}
		retained, err := db.FinishVideoDeletion(ctx, job, payload.VideoID, mediaDir)
		if retained > 0 {
			slog.InfoContext(ctx, "video deletion retained shared or unavailable paths", "video_id", payload.VideoID, "retained_paths", retained)
		}
		return err
	}
}
