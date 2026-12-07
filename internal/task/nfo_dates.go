package task

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"biligo/internal/database"
)

func nfoDate(mode, pubtime, favtime string) string {
	if mode == "favtime" {
		if date := nfoCalendarDate(favtime); date != "" {
			return date
		}
	}
	return nfoCalendarDate(pubtime)
}

func nfoCalendarDate(value string) string {
	if value, err := strconv.ParseInt(value, 10, 64); err == nil && value > 0 && value <= 253402300799 {
		return time.Unix(value, 0).UTC().Format(time.DateOnly)
	}
	if len(value) >= 10 {
		if _, err := time.Parse(time.DateOnly, value[:10]); err == nil {
			return value[:10]
		}
	}
	return ""
}

func RefreshNFODatesHandler(db *database.DB, root string) Handler {
	return func(ctx context.Context, job database.Task, progress func(int64, int64) error) error {
		var payload database.NFODatesPayload
		if json.Unmarshal(job.Payload, &payload) != nil || (payload.TimeType != "favtime" && payload.TimeType != "pubtime") {
			return errors.New("无效的 NFO 日期更新任务")
		}
		library, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer library.Close()
		var after, done int64
		var failures int
		for {
			options, err := db.NFOOptions(ctx)
			if err != nil || options.TimeType != payload.TimeType || !options.Enabled {
				return err
			}
			pages, err := db.NFORecordedPages(ctx, after)
			if err != nil {
				return err
			}
			if len(pages) == 0 {
				break
			}
			for _, page := range pages {
				err := refreshOneNFODate(ctx, db, job, library, root, page, payload.TimeType)
				if errors.Is(err, database.ErrLeaseLost) || ctx.Err() != nil {
					return errors.Join(err, ctx.Err())
				}
				if err != nil {
					failures++
				}
				after, done = page.ID, done+1
			}
			if err := progress(done, -1); err != nil {
				return err
			}
		}
		if failures != 0 {
			return fmt.Errorf("%d 个 NFO 日期更新失败", failures)
		}
		return progress(done, done)
	}
}

func refreshOneNFODate(ctx context.Context, db *database.DB, job database.Task, library *os.Root, root string,
	page database.NFORecordedPage, mode string,
) error {
	media, ok := downloadLibraryPath(root, page.Path)
	date := nfoDate(mode, page.Pubtime, page.Favtime)
	if !ok || date == "" {
		return nil
	}
	if mediaInfo, err := library.Stat(media); err != nil || !mediaInfo.Mode().IsRegular() || mediaInfo.Size() == 0 {
		return nil
	}
	path := strings.TrimSuffix(media, filepath.Ext(media)) + ".nfo"
	info, err := library.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	const maxBytes = 2 << 20
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil
	}
	file, err := library.Open(path)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if len(body) > maxBytes {
		return nil
	}
	updated := rewriteNFODate(body, date)
	if updated == nil || bytes.Equal(updated, body) {
		return nil
	}
	stage := filepath.Join(filepath.Dir(path), ".biligo-nfo-"+rand.Text())
	file, err = library.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer library.Remove(stage)
	_, writeErr := file.Write(updated)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return db.PublishNFODate(ctx, job, page, mode, func() error {
		current, err := library.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) || !current.ModTime().Equal(info.ModTime()) || current.Size() != info.Size() {
			return errors.New("NFO 文件在更新期间发生变化")
		}
		if err := library.Rename(stage, path); err != nil {
			return err
		}
		return syncSidecarParent(library, path)
	})
}

// rewriteNFODate preserves the original XML bytes outside top-level date fields.
func rewriteNFODate(source []byte, date string) []byte {
	type change struct {
		start, end int64
		value      string
	}
	var changes []change
	decoder := xml.NewDecoder(bytes.NewReader(source))
	var depth int
	var rootSeen bool
	var field string
	var contentAt int64
	for {
		before := decoder.InputOffset()
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil
		}
		switch tag := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				if rootSeen || (tag.Name.Local != "movie" && tag.Name.Local != "episodedetails") {
					return nil
				}
				rootSeen = true
			}
			if depth == 2 && (tag.Name.Local == "premiered" || tag.Name.Local == "aired" || tag.Name.Local == "year") {
				field, contentAt = tag.Name.Local, decoder.InputOffset()
			}
		case xml.EndElement:
			if depth == 2 && field != "" && string(source[contentAt-2:contentAt]) != "/>" {
				value := date
				if field == "year" {
					value = date[:4]
				}
				changes = append(changes, change{contentAt, before, value})
			}
			if depth == 2 {
				field = ""
			}
			depth--
		}
	}
	if len(changes) == 0 {
		return nil
	}
	var result bytes.Buffer
	var after int64
	for _, change := range changes {
		result.Write(source[after:change.start])
		result.WriteString(change.value)
		after = change.end
	}
	result.Write(source[after:])
	return result.Bytes()
}
