package task

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

type subtitleCue struct {
	start, end int64
	text       string
}

var subtitleTags = regexp.MustCompile(`</?[A-Za-z][^<>\n]*>`)

func downloadPageSubtitles(ctx context.Context, db *database.DB, client *bilibili.Client, job database.Task,
	page database.DownloadPage, library *os.Root, destination, recordedPath string) error {
	return recordSubtitleResult(ctx, db, job, page, recordedPath, func(sidecarCtx context.Context) error {
		tracks, err := fetchSubtitleTracks(sidecarCtx, db, client, page)
		if err != nil {
			return err
		}
		return writeSubtitleTracks(sidecarCtx, page, tracks, library, destination)
	})
}

func recordSubtitleResult(ctx context.Context, db *database.DB, job database.Task, page database.DownloadPage,
	path string, write func(context.Context) error) error {
	if !page.NeedsSubtitles() {
		return nil
	}
	sidecarCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := write(sidecarCtx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(err, db.RecordPageSubtitles(ctx, job, page, path, err == nil))
}

func fetchSubtitleTracks(ctx context.Context, db *database.DB, client *bilibili.Client, page database.DownloadPage) ([]bilibili.SubtitleTrack, error) {
	cred, err := db.Credential(ctx)
	if err != nil {
		return nil, err
	}
	return client.Subtitles(ctx, cred, page.BVID, page.CID, page.DownloadAISubtitle, page.AISubtitleLanguage)
}

func writeSubtitleTracks(ctx context.Context, page database.DownloadPage, tracks []bilibili.SubtitleTrack,
	library *os.Root, destination string) error {
	base := strings.TrimSuffix(destination, filepath.Ext(destination))
	byLanguage := make(map[string][]subtitleCue)
	for _, track := range tracks {
		cues := cleanSubtitleCues(track.Cues)
		if page.ChapterEndMS > 0 {
			cues = cropSubtitleCues(cues, page.ChapterStartMS, page.ChapterEndMS)
		}
		if len(cues) == 0 {
			continue
		}
		byLanguage[bilibili.NormalizeSubtitleLanguage(track.Language)] = cues
		if err := publishSidecar(ctx, library, base+"."+track.Language+".srt", renderSRT(cues)); err != nil {
			return err
		}
	}
	primary, secondary, both := strings.Cut(page.AISubtitleLanguage, "+")
	if both {
		primary, secondary = bilibili.NormalizeSubtitleLanguage(primary), bilibili.NormalizeSubtitleLanguage(secondary)
		if primary != secondary {
			if merged := mergeSubtitleCues(byLanguage[primary], byLanguage[secondary]); len(merged) != 0 {
				tag := func(lang string) string {
					if lang == "zh-cn" {
						return "zh-CN"
					}
					return lang
				}
				return publishSidecar(ctx, library, base+"."+tag(primary)+"-"+tag(secondary)+".srt", renderSRT(merged))
			}
		}
	}
	return nil
}

func publishSidecar(ctx context.Context, library *os.Root, dest, content string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if info, err := library.Lstat(dest); err == nil {
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("附属文件路径已存在且不可用")
		}
		return syncSidecarParent(library, dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	stage := filepath.Join(filepath.Dir(dest), ".biligo-subtitle-"+rand.Text())
	file, err := library.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	defer library.Remove(stage)
	_, writeErr := file.WriteString(content)
	if err := errors.Join(writeErr, file.Sync(), file.Close(), ctx.Err()); err != nil {
		return err
	}
	if err := library.Link(stage, dest); err != nil {
		if info, lookupErr := library.Lstat(dest); !os.IsExist(err) || lookupErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return err
		}
	}
	return syncSidecarParent(library, dest)
}

func syncSidecarParent(library *os.Root, dest string) error {
	parent, err := library.Open(filepath.Dir(dest))
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}

func cleanSubtitleCues(raw []bilibili.SubtitleCue) []subtitleCue {
	cues := make([]subtitleCue, 0, len(raw))
	for _, item := range raw {
		const maxSeconds = float64(365 * 24 * 3600)
		if item.From < 0 || item.To < item.From || item.To > maxSeconds {
			continue
		}
		content := strings.ReplaceAll(item.Content, "\r", "")
		var lines []string
		for _, line := range strings.Split(content, "\n") {
			line = html.UnescapeString(line)
			line = strings.TrimSpace(subtitleTags.ReplaceAllString(strings.ReplaceAll(line, "\x00", ""), ""))
			if line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) != 0 {
			cues = append(cues, subtitleCue{int64(math.Round(item.From * 1000)), int64(math.Round(item.To * 1000)), strings.Join(lines, "\n")})
		}
	}
	slices.SortStableFunc(cues, func(a, b subtitleCue) int { return int(a.start - b.start) })
	return cues
}

func cropSubtitleCues(cues []subtitleCue, start, end int64) []subtitleCue {
	cropped := cues[:0]
	for _, cue := range cues {
		if cue.end <= start || cue.start >= end {
			continue
		}
		cue.start, cue.end = max(start, cue.start)-start, min(end, cue.end)-start
		cropped = append(cropped, cue)
	}
	return cropped
}

func renderSRT(cues []subtitleCue) string {
	var output strings.Builder
	for i, cue := range cues {
		fmt.Fprintf(&output, "%d\n%s --> %s\n%s\n\n", i+1, srtTimestamp(cue.start), srtTimestamp(cue.end), cue.text)
	}
	return output.String()
}

func srtTimestamp(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func mergeSubtitleCues(primary, secondary []subtitleCue) []subtitleCue {
	if len(primary) == 0 || len(secondary) == 0 {
		return nil
	}
	out := make([]subtitleCue, 0, len(primary))
	first, added := 0, false
	for _, cue := range primary {
		for first < len(secondary) && secondary[first].end <= cue.start {
			first++
		}
		score, top := int64(0), ""
		for _, other := range secondary[first:] {
			if other.start >= cue.end {
				break
			}
			overlap := min(cue.end, other.end) - max(cue.start, other.start)
			if overlap > score {
				score, top = overlap, other.text
			}
		}
		if top != "" && !strings.Contains(cue.text, top) {
			cue.text = top + "\n" + cue.text
			added = true
		}
		out = append(out, cue)
	}
	if !added {
		return nil
	}
	return out
}
