package task

import (
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/media"
)

type audioCoverTarget struct {
	staged      string
	destination string
}

// embedDownloadAudioCovers only changes private staging files. On recovery,
// a staged file already linked to its final path retains its inode.
func embedDownloadAudioCovers(ctx context.Context, db *database.DB, client *bilibili.Client, processor *media.Processor,
	library *os.Root, page database.DownloadPage, work, destination string, targets []audioCoverTarget,
	images map[string]bilibili.CoverImage,
) error {
	if !page.AudioOnly || !strings.EqualFold(filepath.Ext(destination), ".m4a") {
		return nil
	}
	var cover string
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		if _, err := library.Lstat(target.destination); !os.IsNotExist(err) {
			continue
		}
		if info, err := library.Lstat(target.staged); err != nil || !info.Mode().IsRegular() {
			continue
		}
		stage := filepath.Join(library.Name(), target.staged)
		if info, err := processor.Probe(ctx, stage); err == nil && info.HasAttachedPicture() {
			continue
		}
		if cover == "" {
			fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			path, cleanup, err := prepareAudioCover(fetchCtx, db, client, library, page, work, destination, images)
			cancel()
			if cleanup != nil {
				defer cleanup()
			}
			if err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "audio cover unavailable", "page_id", page.ID, "error", err)
			}
			if path == "" || err != nil {
				break
			}
			cover = path
		}
		embedCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := processor.EmbedCover(embedCtx, stage, cover)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "audio cover embedding failed; keeping audio", "page_id", page.ID, "error", err)
		}
	}
	return ctx.Err()
}

func prepareAudioCover(ctx context.Context, db *database.DB, client *bilibili.Client, library *os.Root,
	page database.DownloadPage, work, destination string, images map[string]bilibili.CoverImage,
) (string, func(), error) {
	stem := strings.TrimSuffix(destination, filepath.Ext(destination))
	if cover := existingLibraryCover(library, stem); cover != "" {
		return filepath.Join(library.Name(), filepath.Dir(destination), cover), nil, nil
	}
	meta, err := db.PageMediaMetadata(ctx, page.ID)
	if err != nil {
		return "", nil, err
	}
	candidates := []string{meta.Cover, meta.Thumbnail}
	if meta.MultiPage || !page.M4AOnly {
		candidates[0], candidates[1] = candidates[1], candidates[0]
	}
	var fetchErr error
	for _, value := range candidates {
		address := bilibili.CoverURL(value)
		if address == "" {
			continue
		}
		img, found := images[address]
		if !found {
			img, err = client.CoverImage(ctx, address)
			if err != nil {
				fetchErr = err
				continue
			}
			images[address] = img
		}
		if img.Extension == "" {
			continue
		}
		temporary := filepath.Join(work, ".audio-cover-"+rand.Text()+img.Extension)
		if err := publishSidecar(ctx, library, temporary, string(img.Body)); err != nil {
			_ = library.Remove(temporary)
			return "", nil, err
		}
		return filepath.Join(library.Name(), temporary), func() { _ = library.Remove(temporary) }, nil
	}
	return "", nil, fetchErr
}
