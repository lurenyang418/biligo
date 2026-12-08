package task

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

type libraryGroup struct {
	SeriesDir, SeasonDir, Title, ID       string
	SeriesCover, SeasonCover, SeasonTitle string
	Season, Episode                       int
}

func libraryGroupForPage(ctx context.Context, db *database.DB, page database.DownloadPage, meta database.PageMediaMetadata,
	root, mediaPath string,
) (libraryGroup, error) {
	if page.ChapterEndMS > 0 {
		if page.ChapterSeriesDir == "" {
			return libraryGroup{}, nil
		}
		seriesDir, ok := downloadLibraryPath(root, page.ChapterSeriesDir)
		seasonDir := filepath.Dir(mediaPath)
		if !ok || seriesDir == "." || filepath.Dir(seasonDir) != seriesDir {
			return libraryGroup{}, nil
		}
		group := libraryGroup{SeriesDir: seriesDir, SeasonDir: seasonDir, Title: meta.VideoTitle, ID: page.BVID,
			SeriesCover: meta.Cover, Season: 1, Episode: page.PID}
		if page.ChapterFirstEpisode > 0 {
			season, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(seasonDir), "Season "))
			if err != nil || season < 1 {
				return libraryGroup{}, nil
			}
			media, err := db.NamingMedia(ctx, page)
			if err != nil {
				return libraryGroup{}, err
			}
			group.Title, group.Season, group.Episode = filepath.Base(seriesDir), season, page.ChapterFirstEpisode+page.PID-1
			if page.CollectionID > 0 {
				group.ID = fmt.Sprintf("collection-up-%d", media.CollectionMID)
				group.SeasonTitle, group.SeasonCover = media.CollectionTitle, media.CollectionCover
			} else {
				group.ID = fmt.Sprintf("submission-up-%d", media.SubmissionMID)
				group.SeasonTitle, group.SeasonCover = media.SubmissionSeasonTitle, media.SubmissionCover
			}
			if group.SeasonCover != "" {
				group.SeriesCover = group.SeasonCover
			}
		} else if filepath.Base(seasonDir) != "Season 01" {
			return libraryGroup{}, nil
		}
		return group, nil
	}
	if page.Flat || (!meta.MultiPage && !meta.Collection && page.EpisodeType != database.BangumiKind.EpisodeType()) {
		return libraryGroup{}, nil
	}
	sourceDir, ok := downloadLibraryPath(root, page.Folder)
	if !ok {
		return libraryGroup{}, nil
	}
	media, err := db.NamingMedia(ctx, page)
	if err != nil {
		return libraryGroup{}, err
	}
	settings, err := db.NamingSettings(ctx)
	if err != nil {
		return libraryGroup{}, err
	}
	layout, err := settings.ResolveLayout(sourceDir, media, filepath.Ext(mediaPath))
	if err != nil {
		// A saved media path remains authoritative if its old template is unavailable.
		return libraryGroup{}, nil
	}
	if layout.SeriesDir == "" || layout.SeriesDir == "." || filepath.Dir(layout.Path) != filepath.Dir(mediaPath) {
		return libraryGroup{}, nil
	}
	group := libraryGroup{
		SeriesDir: layout.SeriesDir, SeasonDir: layout.SeasonDir, Title: media.Title, ID: page.BVID,
		SeriesCover: meta.Cover, Season: max(1, media.Season), Episode: page.PID,
	}
	switch {
	case media.Bangumi:
		group.Title, group.Episode = media.Series, max(1, media.Episode)
		if sid, err := strconv.ParseInt(strings.TrimPrefix(media.SeriesID, "ss"), 10, 64); err == nil && sid > 0 {
			group.ID = fmt.Sprintf("ss%d", sid)
		} else {
			group.ID = fmt.Sprintf("bangumi-%d", media.SourceID)
		}
	case media.CollectionAggregate:
		group.Title, group.Episode = filepath.Base(layout.SeriesDir), max(1, media.Episode)
		group.ID = fmt.Sprintf("collection-up-%d", media.CollectionMID)
		group.SeasonCover, group.SeasonTitle = media.CollectionCover, media.CollectionTitle
		if media.CollectionCover != "" {
			group.SeriesCover = media.CollectionCover
		}
	case settings.SubmissionSeasonal() && media.SubmissionGroup:
		group.Title, group.ID = filepath.Base(layout.SeriesDir), fmt.Sprintf("submission-up-%d", media.SubmissionMID)
		group.Season, group.Episode = max(1, media.SubmissionSeason), max(1, media.SubmissionEpisode)
		group.SeasonCover, group.SeasonTitle = media.SubmissionCover, media.SubmissionSeasonTitle
		if media.SubmissionCover != "" {
			group.SeriesCover = media.SubmissionCover
		}
	case media.Collection && settings.CollectionUnified():
		group.Title, group.Episode = media.CollectionTitle, max(1, media.Episode)
		group.ID = fmt.Sprintf("collection-%d", media.SourceID)
		if media.CollectionCover != "" {
			group.SeriesCover = media.CollectionCover
		}
	}
	if group.Title == "" {
		group.Title = filepath.Base(group.SeriesDir)
	}
	if page.GroupChapterKey != "" && (media.CollectionAggregate || settings.SubmissionSeasonal() && media.SubmissionGroup) {
		plan, err := db.GroupChapterPlan(ctx, page)
		if err != nil {
			return libraryGroup{}, err
		}
		if plan.First > 0 {
			group.Episode = plan.First
		}
	}
	return group, nil
}

type directoryNFO struct {
	XMLName      xml.Name
	Title        string    `xml:"title"`
	ShowTitle    string    `xml:"showtitle,omitempty"`
	SeasonNumber int       `xml:"seasonnumber,omitempty"`
	Genres       []string  `xml:"genre,omitempty"`
	Thumb        string    `xml:"thumb,omitempty"`
	UniqueID     libraryID `xml:"uniqueid"`
}

func publishLibraryGroup(ctx context.Context, client *bilibili.Client, library *os.Root, group libraryGroup,
	meta database.PageMediaMetadata, genres []string, images map[string]bilibili.CoverImage, downloadCover bool,
) error {
	if group.SeriesDir == "" {
		return nil
	}
	var poster string
	var err error
	if downloadCover {
		poster, err = publishGroupPoster(ctx, client, library, group.SeriesDir, group.SeriesCover, images)
		if err != nil {
			return err
		}
	}
	series := directoryNFO{
		XMLName: xml.Name{Local: "tvshow"}, Title: group.Title, Genres: genres, Thumb: poster,
		UniqueID: libraryID{Kind: "bilibili", Default: true, Value: group.ID},
	}
	if err := publishDirectoryNFO(ctx, library, filepath.Join(group.SeriesDir, "tvshow.nfo"), series); err != nil || group.SeasonDir == "" {
		return err
	}
	poster = ""
	if downloadCover {
		seasonCover := group.SeasonCover
		if seasonCover == "" {
			seasonCover = meta.Cover
		}
		poster, err = publishGroupPoster(ctx, client, library, group.SeasonDir, seasonCover, images)
		if err != nil {
			return err
		}
	}
	seasonTitle := group.SeasonTitle
	if seasonTitle == "" {
		seasonTitle = fmt.Sprintf("Season %02d", group.Season)
	}
	season := directoryNFO{
		XMLName: xml.Name{Local: "season"}, Title: seasonTitle,
		ShowTitle: group.Title, SeasonNumber: group.Season, Genres: genres, Thumb: poster,
		UniqueID: libraryID{Kind: "bilibili", Default: true, Value: fmt.Sprintf("%s-S%02d", group.ID, group.Season)},
	}
	return publishDirectoryNFO(ctx, library, filepath.Join(group.SeasonDir, "season.nfo"), season)
}

func publishDirectoryNFO(ctx context.Context, library *os.Root, path string, document directoryNFO) error {
	raw, err := xml.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	return publishSidecar(ctx, library, path, xml.Header+string(raw)+"\n")
}

func publishGroupPoster(ctx context.Context, client *bilibili.Client, library *os.Root, dir, address string,
	images map[string]bilibili.CoverImage,
) (string, error) {
	for _, stem := range []string{"poster", "folder"} {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			name := stem + ext
			if info, err := library.Lstat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return name, nil
			}
		}
	}
	address = bilibili.CoverURL(address)
	if address == "" {
		return "", nil
	}
	img, hit := images[address]
	if !hit {
		var err error
		img, err = client.CoverImage(ctx, address)
		if err != nil {
			return "", err
		}
		images[address] = img
	}
	if img.Extension == "" {
		return "", nil
	}
	name := "poster" + img.Extension
	if err := publishSidecar(ctx, library, filepath.Join(dir, name), string(img.Body)); err != nil {
		return "", err
	}
	return name, nil
}
