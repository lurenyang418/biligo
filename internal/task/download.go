package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/downloader"
	"biligo/internal/media"
)

func MediaCDNClient() *http.Client {
	return &http.Client{CheckRedirect: func(request *http.Request, _ []*http.Request) error {
		if !bilibili.MediaURLAllowed(request.URL.String()) {
			return errors.New("media CDN redirect rejected")
		}
		return nil
	}}
}

func FavoriteDownloadHandler(db *database.DB, client *bilibili.Client, fetch *downloader.Downloader, processor *media.Processor, root string) Handler {
	return func(ctx context.Context, job database.Task, _ func(int64, int64) error) error {
		report := func(p database.DownloadTransferProgress) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return db.UpdateDownloadProgress(ctx, job, p)
		}
		var payload database.DownloadPagePayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return err
		}
		page, err := db.DownloadPage(ctx, payload.PageID)
		if err != nil {
			return err
		}
		if !page.Enabled || page.CID <= 0 || page.Charge && !page.ChargeAllowed {
			return database.ErrDownloadUnavailable
		}
		library, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer library.Close()
		if page.Path != nil {
			rel, ok := downloadLibraryPath(root, *page.Path)
			if !ok {
				return database.ErrDownloadUnavailable
			}
			if info, err := library.Stat(rel); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				if err := report(database.DownloadTransferProgress{Phase: "处理附属文件", FileName: filepath.Base(rel),
					Done: info.Size(), Total: info.Size()}); err != nil {
					return err
				}
				if page.ChapterEndMS > 0 {
					return downloadChapterSidecars(ctx, db, client, job, page, library, root, nil)
				}
				return finishPageSidecars(ctx, db, client, job, page, library, rel, *page.Path, nil)
			}
			return errors.New("existing download record references missing or invalid media")
		}
		destDir, ok := downloadLibraryPath(root, page.Folder)
		if !ok {
			return database.ErrDownloadUnavailable
		}
		baseDir := destDir
		if !page.Flat {
			destDir = filepath.Join(destDir, fmt.Sprintf("video-%d", page.VideoID))
		}
		ext := ".mp4"
		if page.AudioOnly {
			ext = ".m4a"
		}
		destination := filepath.Join(destDir, fmt.Sprintf("video-%d-P%d%s", page.VideoID, page.PID, ext))
		names, err := db.NamingSettings(ctx)
		if err != nil {
			return err
		}
		var chapterNaming groupedChapterNaming
		if page.CollectionAggregate && page.CollectionSeason <= 0 {
			aggregation, err := db.CollectionAggregation(ctx, page.CollectionID)
			if err != nil {
				return err
			}
			cred, err := db.Credential(ctx)
			if err != nil {
				return err
			}
			if err := resolveCollectionSeason(ctx, db, client, cred, job, page.CollectionID, aggregation); err != nil {
				return err
			}
		}
		if len(names) != 0 || page.CollectionAggregate || page.EpisodeType == database.BangumiKind.EpisodeType() {
			meta, err := db.NamingMedia(ctx, page)
			if err != nil {
				return err
			}
			if names.SubmissionSeasonal() && meta.SubmissionGroup && meta.SubmissionSeason <= 0 {
				if err := db.PrepareSubmissionSeasons(ctx, job, page.SubmissionID); err != nil {
					return err
				}
				meta, err = db.NamingMedia(ctx, page)
				if err != nil {
					return err
				}
			}
			grouped := !page.Flat && page.GroupChapterKey != "" && (page.CollectionAggregate || names.SubmissionSeasonal() && meta.SubmissionGroup)
			if grouped {
				plan, err := prepareGroupedChapters(ctx, db, client, job, page)
				if err != nil {
					return err
				}
				if plan.First > 0 {
					if page.CollectionAggregate {
						meta.Episode = plan.First
					} else {
						meta.SubmissionEpisode = plan.First
					}
					chapterNaming = groupedChapterNaming{plan: plan, baseDir: baseDir, media: meta, settings: names}
				}
			}
			layout, err := names.ResolveLayout(baseDir, meta, ext)
			if err != nil {
				return fmt.Errorf("resolve download filename: %w", err)
			}
			destination = layout.Path
			chapterNaming.layout = layout
		}
		destDir = filepath.Dir(destination)
		work := filepath.Join(destDir, ".biligo-work", job.ID)
		if err := library.MkdirAll(work, 0o750); err != nil {
			return err
		}
		lock, err := library.OpenFile(filepath.Join(work, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return err
		}
		stage, err := pageDownloadStage(library, work, ext, page.CID)
		if err != nil {
			return err
		}
		stageInfo, err := library.Lstat(stage)
		if os.IsNotExist(err) {
			if err := report(database.DownloadTransferProgress{Phase: "解析直链", FileName: filepath.Base(destination), Total: -1}); err != nil {
				return err
			}
			settings, settingsErr := db.DownloadSettings(ctx)
			if settingsErr != nil {
				return settingsErr
			}
			pageFetcher := fetch
			if settings.ParallelConfigured {
				pageFetcher = fetch.WithWorkers(settings.Workers())
			}
			cred, credentialErr := db.Credential(ctx)
			if credentialErr != nil {
				return credentialErr
			}
			var streams bilibili.PlayURLs
			switch page.EpisodeType {
			case database.BangumiKind.EpisodeType():
				streams, err = client.BangumiPlayURLs(ctx, cred, page.EpisodeID, page.CID)
			case database.PugvKind.EpisodeType():
				streams, err = client.PugvPlayURLs(ctx, cred, page.BVID, page.EpisodeID, page.CID)
			default:
				streams, err = client.PlayURLs(ctx, cred, page.BVID, page.CID)
			}
			if err != nil {
				return err
			}
			if err := processPage(ctx, page, streams, pageFetcher, processor, library, root, work, stage, filepath.Base(destination), report); err != nil {
				return err
			}
			stageInfo, err = library.Lstat(stage)
		} else if err == nil && stageInfo.Mode().IsRegular() {
			if err := report(database.DownloadTransferProgress{Phase: "准备写入", FileName: filepath.Base(destination),
				Done: stageInfo.Size(), Total: stageInfo.Size()}); err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		if !stageInfo.Mode().IsRegular() || stageInfo.Size() == 0 {
			return media.ErrInvalidMedia
		}
		images := make(map[string]bilibili.CoverImage)
		split, err := processDownloadChapters(ctx, db, client, processor, library, root, work, stage, destination, job, page, images, chapterNaming)
		if err != nil {
			return err
		}
		if split {
			cleanDownloadWork(library, root, work)
			return downloadChapterSidecars(ctx, db, client, job, page, library, root, images)
		}
		if page.AudioOnly {
			if err := embedDownloadAudioCovers(ctx, db, client, processor, library, page, work, destination,
				[]audioCoverTarget{{stage, destination}}, images); err != nil {
				return err
			}
			stageInfo, err = library.Lstat(stage)
			if err != nil {
				return err
			}
		}
		if err := library.Link(stage, destination); err != nil {
			final, lookupErr := library.Lstat(destination)
			if !os.IsExist(err) || lookupErr != nil || !os.SameFile(stageInfo, final) {
				return err
			}
		}
		parent, err := library.Open(destDir)
		if err != nil {
			return err
		}
		err = errors.Join(parent.Sync(), parent.Close())
		if err != nil {
			return err
		}
		if err := db.RecordPageDownload(ctx, job, page, destination, stageInfo.Size()); err != nil {
			return err
		}
		cleanDownloadWork(library, root, work)
		return finishPageSidecars(ctx, db, client, job, page, library, destination, destination, images)
	}
}

func finishPageSidecars(ctx context.Context, db *database.DB, client *bilibili.Client, job database.Task,
	page database.DownloadPage, library *os.Root, path, recordedPath string, images map[string]bilibili.CoverImage) error {
	if images == nil {
		images = make(map[string]bilibili.CoverImage)
	}
	libraryErr := downloadLibrarySidecars(ctx, db, client, job, page, library, path, recordedPath, images)
	subtitleErr := downloadPageSubtitles(ctx, db, client, job, page, library, path, recordedPath)
	return errors.Join(libraryErr, subtitleErr)
}

// Keep the lock inode stable for other claimants that may already have it open.
func cleanDownloadWork(library *os.Root, root, work string) {
	if files, err := os.ReadDir(filepath.Join(root, work)); err == nil {
		for _, file := range files {
			if file.Name() != "lock" {
				_ = library.RemoveAll(filepath.Join(work, file.Name()))
			}
		}
	}
}

// Older work directories named the staged result without a CID. Their
// component files supply the identity needed to resume safely after upgrade.
func pageDownloadStage(library *os.Root, work, ext string, cid int64) (string, error) {
	stage := filepath.Join(work, fmt.Sprintf("result-%d%s", cid, ext))
	if _, err := library.Lstat(stage); !os.IsNotExist(err) {
		return stage, err
	}
	previous := filepath.Join(work, "result"+ext)
	info, err := library.Lstat(previous)
	if os.IsNotExist(err) {
		return stage, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return stage, err
	}
	dir, err := library.Open(work)
	if err != nil {
		return "", err
	}
	entries, err := dir.ReadDir(-1)
	if err := errors.Join(err, dir.Close()); err != nil {
		return "", err
	}
	matched := false
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".bin" {
			continue
		}
		prefix, _, _ := strings.Cut(entry.Name(), "-")
		componentCID, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			continue
		}
		if componentCID != cid {
			return stage, nil
		}
		matched = true
	}
	if matched {
		if err := library.Rename(previous, stage); err != nil {
			return "", err
		}
	}
	return stage, nil
}

func downloadLibraryPath(root, filename string) (string, bool) {
	if filepath.IsAbs(filename) {
		abs, err := filepath.Abs(root)
		if err != nil {
			return "", false
		}
		rel, err := filepath.Rel(abs, filename)
		return rel, err == nil && filepath.IsLocal(rel)
	}
	return filepath.Clean(filename), filepath.IsLocal(filename)
}
