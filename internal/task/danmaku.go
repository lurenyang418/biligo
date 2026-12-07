package task

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func DanmakuHandler(db *database.DB, client *bilibili.Client, root string) Handler {
	return func(ctx context.Context, job database.Task, report func(int64, int64) error) error {
		var payload database.DanmakuPayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil {
			return err
		}
		if payload.Scheduled {
			allowed, err := db.ScheduledDanmakuAllowed(ctx, payload.PageID)
			if err != nil || !allowed {
				return err
			}
		}
		page, err := db.DanmakuPage(ctx, payload.PageID)
		if err != nil {
			return err
		}
		path, ok := downloadLibraryPath(root, page.MediaPath)
		if !ok {
			return database.ErrDownloadUnavailable
		}
		library, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer library.Close()
		if info, err := library.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return database.ErrDownloadUnavailable
		}
		destination := strings.TrimSuffix(path, filepath.Ext(path)) + ".zh-CN.default.ass"
		cred, err := db.Credential(ctx)
		if err != nil {
			return err
		}
		detail, err := client.Video(ctx, cred, page.BVID)
		if err != nil {
			return err
		}
		if bilibili.ValidBVID(page.BVID) && detail.BVID != page.BVID {
			return bilibili.ErrUpstream
		}
		pages := detail.Pages
		if len(pages) == 0 {
			pages, err = client.Pages(ctx, cred, page.BVID)
			if err != nil {
				return err
			}
		}
		var part bilibili.Page
		sourcePID := int(page.PID)
		if page.ChapterEndMS > 0 {
			sourcePID = 1
		}
		for _, item := range pages {
			if item.Index == sourcePID {
				part = item
				break
			}
		}
		if part.CID <= 0 {
			return database.ErrDownloadUnavailable
		}
		if part.Duration == 0 && len(pages) == 1 {
			part.Duration = detail.Duration
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		items, err := client.Danmaku(fetchCtx, cred, detail.AID, part.CID, part.Duration, page.ChapterStartMS, page.ChapterEndMS)
		if err != nil {
			return err
		}
		if page.ChapterEndMS > 0 {
			items = cropChapterDanmaku(items, page.ChapterStartMS, page.ChapterEndMS)
		}
		existing, err := readDanmakuFile(library, destination)
		if err != nil {
			return err
		}
		previousCID := page.CID
		if page.CIDSnapshot != nil {
			previousCID = *page.CIDSnapshot
		}
		if previousCID != part.CID {
			existing = ""
		}
		layout, err := db.DanmakuLayout(ctx)
		if err != nil {
			return err
		}
		ass, count, err := renderDanmakuASS(existing, part, items, layout)
		if err != nil {
			return err
		}
		if err := report(int64(len(items)), int64(len(items))); err != nil {
			return err
		}
		if existing != "" && count == 0 {
			return db.RecordDanmaku(ctx, job, page, part.CID, 0, func() error { return nil })
		}
		stage := filepath.Join(filepath.Dir(destination), ".biligo-danmaku-"+rand.Text())
		file, err := library.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if err != nil {
			return err
		}
		defer library.Remove(stage)
		_, writeErr := file.WriteString(ass)
		if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
			return err
		}
		return db.RecordDanmaku(ctx, job, page, part.CID, count, func() error {
			if err := library.Rename(stage, destination); err != nil {
				return err
			}
			return syncSidecarParent(library, destination)
		})
	}
}

func cropChapterDanmaku(items []bilibili.DanmakuElement, start, end int64) []bilibili.DanmakuElement {
	cropped := items[:0]
	for _, item := range items {
		if item.Progress >= start && item.Progress < end {
			item.Progress -= start
			cropped = append(cropped, item)
		}
	}
	return cropped
}

func readDanmakuFile(library *os.Root, path string) (string, error) {
	const maxASS = 64 << 20
	info, err := library.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxASS {
		return "", errors.New("弹幕文件路径已存在且不可用")
	}
	input, err := library.Open(path)
	if err != nil {
		return "", err
	}
	defer input.Close()
	raw, err := io.ReadAll(io.LimitReader(input, maxASS+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxASS {
		return "", errors.New("弹幕文件过大")
	}
	return string(raw), nil
}

const assEventFormat = "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"
const assEvents = "[Events]\n" + assEventFormat + "\n"

func renderDanmakuASS(existing string, page bilibili.Page, items []bilibili.DanmakuElement, layout database.DanmakuLayout) (string, int, error) {
	width, height := 1280, 720
	if w, h := page.Dimension.Width, page.Dimension.Height; w != nil && h != nil && *w > 0 && *h > 0 && *w <= 16384 && *h <= 16384 {
		width = min(16384, max(1, *w*height / *h))
	}
	var ass strings.Builder
	seen := make(map[string]bool)
	if existing == "" {
		fmt.Fprintf(&ass, "[Script Info]\nScriptType: v4.00+\nPlayResX: %d\nPlayResY: %d\nWrapStyle: 2\n\n"+
			"[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n"+
			"Style: Float,%s,%d,&H%02XFFFFFF,&H00FFFFFF,&H%02X000000,&H00000000,%d,0,0,0,100,100,0,0,1,%.2f,0,7,0,0,0,1\n\n%s",
			width, height, layout.Font, layout.FontSize, layout.Opacity, layout.Opacity, assBold(layout.Bold), layout.Outline, assEvents)
	} else {
		events := strings.LastIndex(existing, "[Events]")
		if events < 0 || !strings.Contains(existing[events:], assEventFormat) {
			return "", 0, errors.New("现有弹幕文件缺少兼容的 ASS Events 格式")
		}
		width, height = readASSMetadata(existing, seen, width, height)
		ass.WriteString(existing)
		if !strings.HasSuffix(existing, "\n") {
			ass.WriteByte('\n')
		}
	}
	scale := float64(height) / 720
	font := max(1, int(math.Round(float64(layout.FontSize)*scale)))
	outline := layout.Outline * scale
	laneHeight := max(1, int(math.Ceil(max(float64(layout.LaneSize)*scale, float64(font)+2*outline))))
	floatLanes := make([]danmakuLane, int(float64(height)*layout.FloatPercentage)/laneHeight)
	bottomLanes := make([]danmakuLane, int(float64(height)*min(layout.BottomPercentage, 1-layout.FloatPercentage))/laneHeight)
	duration := int64(math.Round(layout.Duration * 1000))
	offset := int64(math.Round(layout.TimeOffset * 1000))
	gap := layout.HorizontalGap * scale
	style := fmt.Sprintf(`\fn%s\fs%d\b%d\bord%.2f\alpha&H%02X&`, layout.Font, font, assBold(layout.Bold), outline, layout.Opacity)
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b bilibili.DanmakuElement) int { return cmp.Compare(a.Progress, b.Progress) })
	count := 0
	for _, item := range items {
		text := strings.TrimSpace(strings.Map(func(r rune) rune {
			switch r {
			case '{':
				return '｛'
			case '}':
				return '｝'
			case '\\':
				return '＼'
			case '\r', '\n', '\t':
				return ' '
			default:
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}
		}, item.Text))
		start := item.Progress + offset
		if text == "" || start < 0 {
			continue
		}
		id := danmakuID(item)
		if seen[id] {
			continue
		}
		units := 0
		for _, char := range text {
			units += 3
			if char <= unicode.MaxASCII {
				units--
			}
		}
		textWidth := max(1, int(math.Ceil(float64(units)*float64(font)*layout.WidthRatio/3)))
		lanes := floatLanes
		mode := item.Mode
		switch mode {
		case 4:
			lanes = bottomLanes
		case 5, 6:
		default:
			mode = 1
		}
		lane, start := placeDanmaku(lanes, mode, start, duration, width, textWidth, gap)
		if lane < 0 {
			continue
		}
		y := lane * laneHeight
		effect := fmt.Sprintf(`\an7\move(%d,%d,%d,%d)`, width, y, -textWidth, y)
		switch mode {
		case 4:
			effect = fmt.Sprintf(`\an2\pos(%d,%d)`, width/2, height-y)
		case 5:
			effect = fmt.Sprintf(`\an8\pos(%d,%d)`, width/2, y)
		case 6:
			effect = fmt.Sprintf(`\an7\move(%d,%d,%d,%d)`, -textWidth, y, width, y)
		}
		color := item.Color
		fmt.Fprintf(&ass, "Dialogue: 2,%s,%s,Float,bsync-dm|%s|%d,0,0,0,,{%s%s\\c&H%02X%02X%02X&}%s\n",
			assTime(start), assTime(start+duration), id, item.SentAt, effect, style, color&255, color>>8&255, color>>16&255, text)
		seen[id] = true
		count++
	}
	return ass.String(), count, nil
}

func assBold(enabled bool) int {
	if enabled {
		return 1
	}
	return 0
}

type danmakuLane struct {
	start       int64
	width, mode int
}

func placeDanmaku(lanes []danmakuLane, mode int, start, duration int64, canvas, width int, gap float64) (int, int64) {
	best, available := -1, start+1000
	for index, lane := range lanes {
		ready := start
		if lane.width > 0 {
			wait := duration
			if mode == lane.mode && (mode == 1 || mode == 6) {
				// Allow entry after the preceding tail clears the gap, and make
				// sure the faster line cannot catch the slower one before exit.
				longest := float64(max(width, lane.width))
				wait = int64(math.Ceil(float64(duration) * min(1, (longest+gap)/(float64(canvas)+longest))))
			}
			ready = max(start, lane.start+wait)
		}
		if ready < available {
			best, available = index, ready
			if ready == start {
				break
			}
		}
	}
	if best >= 0 {
		lanes[best] = danmakuLane{start: available, width: width, mode: mode}
	}
	return best, available
}

func readASSMetadata(existing string, seen map[string]bool, width, height int) (int, int) {
	for line := range strings.SplitSeq(existing, "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "PlayResX", "PlayResY":
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err == nil && n > 0 && n <= 16384 {
				if key == "PlayResX" {
					width = n
				} else {
					height = n
				}
			}
		case "Dialogue":
			fields := strings.SplitN(value, ",", 6)
			if len(fields) >= 5 {
				name, ok := strings.CutPrefix(fields[4], "bsync-dm|")
				id, _, found := strings.Cut(name, "|")
				if ok && found {
					seen[id] = true
				}
			}
		}
	}
	return width, height
}

func danmakuID(item bilibili.DanmakuElement) string {
	if len(item.ID) <= 32 {
		if _, err := strconv.ParseUint(item.ID, 10, 64); err == nil {
			return item.ID
		}
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%d/%s", item.Progress, item.SentAt, item.Mode, item.Color, item.Text)))
	return fmt.Sprintf("%x", sum[:12])
}

func assTime(ms int64) string {
	cs := ms / 10
	return fmt.Sprintf("%d:%02d:%02d.%02d", cs/360000, cs/6000%60, cs/100%60, cs%100)
}
