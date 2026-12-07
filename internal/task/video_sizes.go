package task

import (
	"context"
	"math"
	"os"

	"biligo/internal/database"
)

func VideoSizeBackfillHandler(db *database.DB, root string) Handler {
	return func(ctx context.Context, job database.Task, _ func(int64, int64) error) error {
		library, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer library.Close()
		var after int64
		for {
			ids, err := db.VideosMissingSize(ctx, after)
			if err != nil || len(ids) == 0 {
				return err
			}
			for _, id := range ids {
				paths, err := db.VideoMediaPaths(ctx, id)
				if err != nil {
					return err
				}
				// Several chapters can point to the same media file.
				seen := make(map[string]bool, len(paths))
				var size int64
				for _, path := range paths {
					if err := ctx.Err(); err != nil {
						return err
					}
					rel, ok := downloadLibraryPath(root, path)
					if !ok || seen[rel] {
						continue
					}
					seen[rel] = true
					info, err := library.Stat(rel)
					if err == nil && info.Mode().IsRegular() {
						size += min(info.Size(), math.MaxInt64-size)
					}
				}
				if len(paths) > 0 {
					if err := db.RecordVideoSize(ctx, job, id, paths, size); err != nil {
						return err
					}
				}
				after = id
			}
		}
	}
}
