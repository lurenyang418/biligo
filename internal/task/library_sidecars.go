package task

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

type libraryNFO struct {
	XMLName       xml.Name
	Title         string      `xml:"title"`
	OriginalTitle string      `xml:"originaltitle,omitempty"`
	ShowTitle     string      `xml:"showtitle,omitempty"`
	Plot          string      `xml:"plot,omitempty"`
	Genres        []string    `xml:"genre,omitempty"`
	Published     string      `xml:"premiered,omitempty"`
	Runtime       int64       `xml:"runtime,omitempty"`
	Director      string      `xml:"director,omitempty"`
	Season        int32       `xml:"season,omitempty"`
	Episode       int         `xml:"episode,omitempty"`
	SortTitle     string      `xml:"sorttitle,omitempty"`
	Set           *librarySet `xml:"set,omitempty"`
	Thumb         string      `xml:"thumb,omitempty"`
	UniqueID      libraryID   `xml:"uniqueid"`
}

type librarySet struct {
	Name string `xml:"name"`
}

type libraryID struct {
	Kind    string `xml:"type,attr"`
	Default bool   `xml:"default,attr"`
	Value   string `xml:",chardata"`
}

func downloadLibrarySidecars(ctx context.Context, db *database.DB, client *bilibili.Client, job database.Task,
	page database.DownloadPage, library *os.Root, mediaPath, recordedPath string, images map[string]bilibili.CoverImage) error {
	if page.AudioOnly && page.M4AOnly {
		return nil
	}
	sidecarCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	meta, err := db.PageMediaMetadata(sidecarCtx, page.ID)
	if err != nil {
		return err
	}
	stem := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath))
	cover := existingLibraryCover(library, stem)
	var coverErr, nfoErr error
	mask, state := 0, 0
	if !page.DownloadCover {
		if page.Status&database.PageCoverMask != database.PageCoverMask {
			mask |= database.PageCoverMask
			state |= librarySidecarStatus(nil)
		}
	} else if page.Status&database.PageCoverMask != database.PageCoverMask {
		if cover == "" {
			cover, coverErr = fetchLibraryCover(sidecarCtx, client, library, meta, stem, images)
		}
		mask |= database.PageCoverMask
		state |= librarySidecarStatus(coverErr)
	}
	if !page.DownloadNFO {
		if page.Status&database.PageNFOMask != database.PageNFOMask {
			mask |= database.PageNFOMask
			state |= librarySidecarStatus(nil) << 6
		}
	} else if coverErr == nil {
		group, groupErr := libraryGroupForPage(sidecarCtx, db, page, meta, library.Name(), mediaPath)
		if groupErr != nil {
			nfoErr = groupErr
		} else if group.SeriesDir != "" || page.Status&database.PageNFOMask != database.PageNFOMask {
			nfoErr = createLibraryNFO(sidecarCtx, db, client, page, library, stem+".nfo", cover, meta, group, images)
		}
		if group.SeriesDir != "" || nfoErr != nil || page.Status&database.PageNFOMask != database.PageNFOMask {
			mask |= database.PageNFOMask
			state |= librarySidecarStatus(nfoErr) << 6
		}
	}
	if mask == 0 {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(coverErr, nfoErr, db.RecordPageMediaSidecars(ctx, job, page, recordedPath, mask, state))
}

func librarySidecarStatus(err error) int {
	if err != nil {
		return 1
	}
	return 7
}

func existingLibraryCover(library *os.Root, stem string) string {
	for _, suffix := range []string{"-thumb", "-poster"} {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			path := stem + suffix + ext
			if info, err := library.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return filepath.Base(path)
			}
		}
	}
	return ""
}

func fetchLibraryCover(ctx context.Context, client *bilibili.Client, library *os.Root,
	meta database.PageMediaMetadata, stem string, images map[string]bilibili.CoverImage) (string, error) {
	var fetchErr error
	for _, candidate := range []struct{ address, suffix string }{{meta.Thumbnail, "-thumb"}, {meta.Cover, "-poster"}} {
		address := bilibili.CoverURL(candidate.address)
		if address == "" {
			continue
		}
		img, ok := images[address]
		if !ok {
			var err error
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
		dest := stem + candidate.suffix + img.Extension
		if err := publishSidecar(ctx, library, dest, string(img.Body)); err != nil {
			return "", err
		}
		return filepath.Base(dest), nil
	}
	return "", fetchErr
}

func createLibraryNFO(ctx context.Context, db *database.DB, client *bilibili.Client, page database.DownloadPage,
	library *os.Root, destination, cover string, meta database.PageMediaMetadata,
	group libraryGroup, images map[string]bilibili.CoverImage,
) error {
	info, err := library.Lstat(destination)
	present := err == nil && info.Mode().IsRegular() && info.Size() > 0
	if present && group.SeriesDir == "" {
		return syncSidecarParent(library, destination)
	}
	options, err := db.NFOOptions(ctx)
	if err != nil || !options.Enabled {
		return err
	}
	var genres []string
	if options.IncludeGenre {
		genres = db.LegacyVideoGenres(ctx, page.VideoID)
		if len(genres) == 0 {
			if credential, err := db.Credential(ctx); err == nil {
				genres, _ = client.VideoTags(ctx, credential, page.BVID)
			}
		}
		if len(genres) == 0 && page.EpisodeType == database.BangumiKind.EpisodeType() {
			genres = []string{"动画"}
		}
	}
	if !present {
		data, err := renderLibraryNFO(page, meta, cover, options.TimeType, genres, group)
		if err != nil {
			return err
		}
		if err := publishSidecar(ctx, library, destination, data); err != nil {
			return err
		}
	}
	return publishLibraryGroup(ctx, client, library, group, meta, genres, images, page.DownloadCover)
}

func renderLibraryNFO(page database.DownloadPage, meta database.PageMediaMetadata, cover, mode string, genres []string, group libraryGroup) (string, error) {
	nfo := libraryNFO{
		XMLName: xml.Name{Local: "movie"}, Title: meta.VideoTitle, Plot: meta.Plot,
		Director: meta.Author, Thumb: cover, UniqueID: libraryID{Kind: "bilibili", Default: true, Value: page.BVID},
		Published: nfoDate(mode, meta.Pubtime, meta.Favtime), Genres: genres,
	}
	duration := meta.Duration
	if page.ChapterEndMS > 0 {
		duration = (page.ChapterEndMS - page.ChapterStartMS + 999) / 1000
		nfo.Title = meta.PageTitle
		nfo.OriginalTitle = meta.VideoTitle
		if group.SeriesDir != "" {
			nfo.XMLName.Local, nfo.ShowTitle = "episodedetails", group.Title
			nfo.Season, nfo.Episode = int32(group.Season), group.Episode
		} else {
			nfo.Set = &librarySet{Name: meta.VideoTitle}
		}
		nfo.SortTitle = fmt.Sprintf("%02d - %s", page.PID, nfo.Title)
		nfo.UniqueID.Value = fmt.Sprintf("%s-chapter-%02d", page.BVID, page.PID)
	} else if group.SeriesDir != "" {
		nfo.XMLName.Local, nfo.ShowTitle = "episodedetails", group.Title
		nfo.Season, nfo.Episode = int32(group.Season), group.Episode
		if meta.MultiPage {
			nfo.Title, nfo.OriginalTitle = meta.PageTitle, meta.VideoTitle
			nfo.UniqueID.Value = fmt.Sprintf("%s-P%d", page.BVID, page.PID)
		} else if page.EpisodeID != "" {
			nfo.UniqueID.Value = "ep" + page.EpisodeID
		}
	} else if meta.MultiPage {
		nfo.XMLName.Local = "episodedetails"
		nfo.Title, nfo.OriginalTitle = meta.PageTitle, meta.VideoTitle
		nfo.Season, nfo.Episode = max(1, meta.Season), page.PID
		nfo.UniqueID.Value = fmt.Sprintf("%s-P%d", page.BVID, page.PID)
	}
	if duration > 0 {
		nfo.Runtime = 1 + (duration-1)/60
	}
	raw, err := xml.MarshalIndent(nfo, "", "  ")
	if err != nil {
		return "", err
	}
	return xml.Header + string(raw) + "\n", nil
}
