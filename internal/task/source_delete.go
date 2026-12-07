package task

import (
	"context"
	"encoding/json"
	"log/slog"

	"biligo/internal/database"
)

func SourceDeleteHandler(db *database.DB, mediaDir string) Handler {
	return func(ctx context.Context, job database.Task, _ func(int64, int64) error) error {
		var input database.DeleteSourcePayload
		if err := json.Unmarshal(job.Payload, &input); err != nil {
			return err
		}
		retained, err := db.DeleteSource(ctx, job, input, mediaDir)
		if retained > 0 {
			slog.InfoContext(ctx, "source deletion retained shared or unavailable paths", "source_type", input.Kind, "source_id", input.ID, "retained_paths", retained)
		}
		return err
	}
}
