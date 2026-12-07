package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/media"
	"biligo/internal/naming"
)

type chapterRange struct {
	Title          string
	StartMS, EndMS int64
}

type chapterOutputs struct {
	Paths     []string
	SeriesDir string
	Grouped   bool
}

type groupedChapterNaming struct {
	plan     database.GroupChapterPlan
	baseDir  string
	layout   naming.Layout
	media    naming.Media
	settings naming.Settings
}

func planChapterRanges(points []bilibili.PlayerChapter) ([]chapterRange, error) {
	var ranges []chapterRange
	for _, point := range points {
		if point.From < 0 || point.To <= point.From || point.To > int64((365*24*time.Hour)/time.Second) {
			continue
		}
		start := point.From * 1000
		if len(ranges) > 0 && start <= ranges[len(ranges)-1].StartMS {
			return nil, errors.New("播放器章节起点没有按时间递增")
		}
		title := strings.TrimSpace(point.Title)
		if title == "" {
			title = fmt.Sprintf("章节 %d", len(ranges)+1)
		}
		ranges = append(ranges, chapterRange{title, start, point.To * 1000})
	}
	for i := 0; i+1 < len(ranges); i++ {
		ranges[i].EndMS = ranges[i+1].StartMS
	}
	if len(ranges) > 0 {
		ranges[0].StartMS = 0
	}
	return ranges, nil
}

func processDownloadChapters(ctx context.Context, db *database.DB, client *bilibili.Client,
	processor *media.Processor, library *os.Root, root, downloadWork, stage, destination string,
	job database.Task, page database.DownloadPage, images map[string]bilibili.CoverImage, group groupedChapterNaming) (bool, error) {
	if !page.SplitChapters || page.PID != 1 {
		return false, nil
	}
	work := filepath.Join(downloadWork, fmt.Sprintf("chapters-%d", page.CID))
	manifest := filepath.Join(work, "ranges.json")
	ranges, err := readChapterRanges(library, manifest)
	if os.IsNotExist(err) {
		if group.plan.First > 0 {
			if group.plan.CID != page.CID {
				return false, nil
			}
			if err := json.Unmarshal(group.plan.Ranges, &ranges); err != nil {
				return false, err
			}
		} else {
			cred, err := db.Credential(ctx)
			if err != nil {
				return false, err
			}
			points, err := client.Chapters(ctx, cred, page.BVID, page.CID)
			if err != nil {
				return keepOriginalForChapterError(ctx, err)
			}
			ranges, err = planChapterRanges(points)
			if err != nil {
				return keepOriginalForChapterError(ctx, err)
			}
		}
		if len(ranges) < 2 {
			return false, nil
		}
		if info, err := processor.Probe(ctx, filepath.Join(root, stage)); err == nil && info.Duration.Milliseconds() > ranges[len(ranges)-1].StartMS {
			ranges[len(ranges)-1].EndMS = info.Duration.Milliseconds()
		}
		if err := library.RemoveAll(work); err != nil {
			return false, err
		}
		if err := library.MkdirAll(work, 0o750); err != nil {
			return false, err
		}
		clipNames, moments := chapterSplitInputs(root, work, filepath.Ext(destination), ranges)
		if err := processor.Split(ctx, filepath.Join(root, stage), clipNames, moments); err != nil {
			return keepOriginalForChapterError(ctx, err)
		}
		payload, err := json.Marshal(ranges)
		if err != nil {
			return false, err
		}
		if err := publishSidecar(ctx, library, manifest, string(payload)); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	ext := filepath.Ext(destination)
	outputs, err := planChapterOutputs(ctx, db, library, page, work, destination, ranges, group)
	if err != nil {
		return false, err
	}
	if outputs.SeriesDir != "" {
		seasonDir := filepath.Dir(outputs.Paths[0])
		if err := library.MkdirAll(seasonDir, 0o750); err != nil {
			return false, err
		}
		if err := syncSidecarParent(library, seasonDir); err != nil {
			return false, err
		}
	}
	if page.AudioOnly {
		targets := make([]audioCoverTarget, 0, len(ranges))
		for i := range ranges {
			targets = append(targets, audioCoverTarget{
				staged:      filepath.Join(work, chapterClipName(i, ext)),
				destination: outputs.Paths[i],
			})
		}
		if err := embedDownloadAudioCovers(ctx, db, client, processor, library, page, work, destination, targets, images); err != nil {
			return false, err
		}
	}
	chapters := make([]database.DownloadChapter, 0, len(ranges))
	var total int64
	for i, span := range ranges {
		clip := filepath.Join(work, chapterClipName(i, ext))
		info, err := library.Lstat(clip)
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return false, media.ErrInvalidMedia
		}
		total += info.Size()
		chapters = append(chapters, database.DownloadChapter{
			Path: outputs.Paths[i], SeriesDir: outputs.SeriesDir, Title: span.Title, StartMS: span.StartMS, EndMS: span.EndMS,
		})
	}
	err = db.RecordPageChapters(ctx, job, page, chapters, total, func() error {
		for i, chapter := range chapters {
			after, err := library.Lstat(chapter.Path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			before, err := library.Lstat(filepath.Join(work, chapterClipName(i, ext)))
			if err != nil || !os.SameFile(before, after) {
				return fmt.Errorf("章节目标文件已存在: %s", filepath.Base(chapter.Path))
			}
		}
		for i, chapter := range chapters {
			clip := filepath.Join(work, chapterClipName(i, ext))
			if err := library.Link(clip, chapter.Path); err != nil {
				before, firstErr := library.Lstat(clip)
				after, secondErr := library.Lstat(chapter.Path)
				if !os.IsExist(err) || firstErr != nil || secondErr != nil || !os.SameFile(before, after) {
					return err
				}
			}
		}
		return syncSidecarParent(library, outputs.Paths[0])
	})
	return err == nil, err
}

func planChapterOutputs(ctx context.Context, db *database.DB, library *os.Root, page database.DownloadPage, work, destination string, ranges []chapterRange, group groupedChapterNaming) (chapterOutputs, error) {
	var result chapterOutputs
	manifest := filepath.Join(work, "outputs.json")
	ext, parent := filepath.Ext(destination), filepath.Dir(destination)
	err := readChapterWorkJSON(library, manifest, &result)
	if os.IsNotExist(err) {
		names, err := db.NamingSettings(ctx)
		if err != nil {
			return result, err
		}
		meta, err := db.NamingMedia(ctx, page)
		if err != nil {
			return result, err
		}
		season := names.ChapterSeason(meta) && !(page.SubmissionID > 0 && names.SubmissionSeasonal())
		var reserved []chapterRange
		grouped := group.plan.First > 0 && group.layout.SeriesDir != "" && group.plan.CID == page.CID &&
			json.Unmarshal(group.plan.Ranges, &reserved) == nil && len(reserved) == len(ranges)
		stem := strings.TrimSuffix(destination, ext)
		if season || grouped {
			// Work staged before output manifests existed may already have links
			// under the old chapter names. Finish publishing to those same paths.
			for i := range ranges {
				staged, stageErr := library.Lstat(filepath.Join(work, chapterClipName(i, ext)))
				published, publishedErr := library.Lstat(fmt.Sprintf("%s-C%02d%s", stem, i+1, ext))
				if stageErr == nil && publishedErr == nil && os.SameFile(staged, published) {
					season = false
					grouped = false
					break
				}
			}
		}
		for i, span := range ranges {
			out := fmt.Sprintf("%s-C%02d%s", stem, i+1, ext)
			if season {
				result.SeriesDir = parent
				name, err := names.ChapterFilename(meta, i+1, span.Title, ext)
				if err != nil {
					return chapterOutputs{}, err
				}
				out = filepath.Join(parent, "Season 01", name)
			} else if grouped {
				result.Grouped, result.SeriesDir = true, group.layout.SeriesDir
				meta := group.media
				meta.PID, meta.PageTitle, meta.MultiPage = i+1, span.Title, true
				meta.Episode, meta.SubmissionEpisode = group.plan.First+i, group.plan.First+i
				meta.Chapter = true
				layout, err := group.settings.ResolveLayout(group.baseDir, meta, ext)
				if err != nil {
					return chapterOutputs{}, err
				}
				out = layout.Path
			}
			result.Paths = append(result.Paths, out)
		}
		if err := validateChapterOutputs(result, len(ranges), destination); err != nil {
			return chapterOutputs{}, err
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return chapterOutputs{}, err
		}
		if err := publishSidecar(ctx, library, manifest, string(raw)); err != nil {
			return chapterOutputs{}, err
		}
		return result, nil
	}
	if err != nil {
		return chapterOutputs{}, err
	}
	return result, validateChapterOutputs(result, len(ranges), destination)
}

func validateChapterOutputs(plan chapterOutputs, count int, destination string) error {
	if len(plan.Paths) != count {
		return media.ErrInvalidMedia
	}
	parent := filepath.Dir(destination)
	if plan.SeriesDir != "" {
		seriesParent := parent
		if plan.Grouped {
			seriesParent = filepath.Dir(parent)
		}
		if !filepath.IsLocal(plan.SeriesDir) || plan.SeriesDir != seriesParent {
			return media.ErrInvalidMedia
		}
		if !plan.Grouped {
			parent = filepath.Join(parent, "Season 01")
		}
	}
	seen := make(map[string]bool, len(plan.Paths))
	for _, path := range plan.Paths {
		if !filepath.IsLocal(path) || filepath.Clean(path) != path || filepath.Dir(path) != parent || !plan.Grouped && path == destination || filepath.Ext(path) != filepath.Ext(destination) {
			return media.ErrInvalidMedia
		}
		key := strings.ToLower(path)
		if seen[key] {
			return fmt.Errorf("章节命名模板生成了重复的文件名: %s", filepath.Base(path))
		}
		seen[key] = true
	}
	return nil
}

func keepOriginalForChapterError(ctx context.Context, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	slog.WarnContext(ctx, "chapter split skipped; keeping downloaded media", "error", err)
	return false, nil
}

func chapterSplitInputs(root, work, ext string, ranges []chapterRange) ([]string, []time.Duration) {
	files := make([]string, 0, len(ranges))
	points := make([]time.Duration, 0, len(ranges)-1)
	for i, span := range ranges {
		files = append(files, filepath.Join(root, work, chapterClipName(i, ext)))
		if i > 0 {
			points = append(points, time.Duration(span.StartMS)*time.Millisecond)
		}
	}
	return files, points
}

func chapterClipName(index int, ext string) string {
	return fmt.Sprintf("chapter-%06d%s", index, ext)
}

func readChapterRanges(library *os.Root, path string) ([]chapterRange, error) {
	var ranges []chapterRange
	if err := readChapterWorkJSON(library, path, &ranges); err != nil {
		return nil, err
	}
	if len(ranges) < 2 {
		return nil, media.ErrInvalidMedia
	}
	var boundary int64
	for _, span := range ranges {
		if span.StartMS != boundary || span.EndMS <= span.StartMS || span.Title == "" {
			return nil, media.ErrInvalidMedia
		}
		boundary = span.EndMS
	}
	return ranges, nil
}

func readChapterWorkJSON(library *os.Root, path string, out any) error {
	const maxManifest = 1 << 20
	info, err := library.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxManifest {
		return media.ErrInvalidMedia
	}
	file, err := library.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxManifest+1))
	if err != nil {
		return err
	}
	if len(raw) > maxManifest || json.Unmarshal(raw, out) != nil {
		return media.ErrInvalidMedia
	}
	return nil
}

func downloadChapterSidecars(ctx context.Context, db *database.DB, client *bilibili.Client,
	job database.Task, page database.DownloadPage, library *os.Root, root string, images map[string]bilibili.CoverImage) error {
	ids, err := db.ChapterPageIDs(ctx, page.ID)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		ids = []int32{page.ID}
	}
	var tracks []bilibili.SubtitleTrack
	fetched := false
	if images == nil {
		images = make(map[string]bilibili.CoverImage)
	}
	for _, id := range ids {
		part, err := db.DownloadPage(ctx, id)
		if err != nil {
			return err
		}
		if part.Path == nil {
			return database.ErrDownloadUnavailable
		}
		rel, ok := downloadLibraryPath(root, *part.Path)
		if !ok {
			return database.ErrDownloadUnavailable
		}
		if err := downloadLibrarySidecars(ctx, db, client, job, part, library, rel, *part.Path, images); err != nil {
			return err
		}
		err = recordSubtitleResult(ctx, db, job, part, *part.Path, func(sidecarCtx context.Context) error {
			if !fetched {
				var err error
				tracks, err = fetchSubtitleTracks(sidecarCtx, db, client, part)
				if err != nil {
					return err
				}
				fetched = true
			}
			return writeSubtitleTracks(sidecarCtx, part, tracks, library, rel)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
