package task

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"biligo/internal/database"
	"biligo/internal/media"
)

const MergeDownloadedMedia = "merge_downloaded_media"

type MergePayload struct {
	Video  string `json:"video"`
	Audio  string `json:"audio"`
	Output string `json:"output"`
}

func EnqueueMerge(ctx context.Context, db *database.DB, payload MergePayload, priority int) (string, error) {
	if err := validateMergePaths(payload); err != nil {
		return "", err
	}
	payload.Output = filepath.Clean(payload.Output)
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return db.EnqueueTask(ctx, database.TaskSpec{
		Type: MergeDownloadedMedia, DedupeKey: payload.Output, Payload: data, Priority: priority,
	})
}

func validateMergePaths(payload MergePayload) error {
	for _, name := range []string{payload.Video, payload.Audio, payload.Output} {
		if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
			return errors.New("media task paths must be relative to the library")
		}
	}
	return nil
}

// MergeHandler accepts locally produced file names relative to the media root.
// Inputs are immutable for this job. Re-execution can atomically replace the
// merged result, including after a successful publish with a lost DB lease.
func MergeHandler(root string, processor *media.Processor) Handler {
	return func(ctx context.Context, record database.Task, report func(done, total int64) error) error {
		var payload MergePayload
		if err := json.Unmarshal(record.Payload, &payload); err != nil {
			return err
		}
		if err := validateMergePaths(payload); err != nil {
			return err
		}
		library, err := filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		library, err = filepath.Abs(library)
		if err != nil {
			return err
		}
		view, err := os.OpenRoot(library)
		if err != nil {
			return err
		}
		defer view.Close()
		for _, name := range []string{payload.Video, payload.Audio} {
			stat, err := view.Stat(name)
			if err != nil {
				return err
			}
			if !stat.Mode().IsRegular() {
				return errors.New("media input must be a regular file")
			}
		}
		output := filepath.Clean(payload.Output)
		if err := view.MkdirAll(filepath.Dir(output), 0o750); err != nil {
			return err
		}
		if _, err := view.Lstat(output); err == nil {
			final, err := view.Stat(output)
			if err != nil {
				return err
			}
			for _, name := range []string{payload.Video, payload.Audio} {
				input, err := view.Stat(name)
				if err != nil {
					return err
				}
				if os.SameFile(final, input) {
					return errors.New("merge output cannot overwrite a source stream")
				}
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := report(0, 1); err != nil {
			return err
		}
		if err := processor.Merge(ctx, filepath.Join(library, payload.Video), filepath.Join(library, payload.Audio), filepath.Join(library, output)); err != nil {
			return err
		}
		return report(1, 1)
	}
}
