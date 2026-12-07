package naming

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"time"
)

type Settings map[string]json.RawMessage

func DefaultSettings() Settings {
	return Settings{
		"video_name":              json.RawMessage(`"{{title}}"`),
		"page_name":               json.RawMessage(`"{{title}}"`),
		"multi_page_name":         json.RawMessage(`"P{{pid_pad}} - {{ptitle}}"`),
		"bangumi_name":            json.RawMessage(`"{{series_title}} S{{season_pad}}E{{pid_pad}} - {{ptitle}}"`),
		"folder_structure":        json.RawMessage(`"Season {{season_pad}}"`),
		"bangumi_folder_name":     json.RawMessage(`"{{series_title}}"`),
		"collection_unified_name": json.RawMessage(`"S01E{{episode_pad}}{{#if is_multi_page}}P{{pid_pad}}{{/if}} - {{title}}"`),
		"time_format":             json.RawMessage(`"%Y-%m-%d"`),
	}
}

func IsSetting(key string) bool {
	switch key {
	case "video_name", "page_name", "multi_page_name", "bangumi_name", "folder_structure",
		"bangumi_folder_name", "collection_folder_mode", "collection_unified_name", "time_format",
		"multi_page_use_season_structure", "collection_use_season_structure", "bangumi_use_season_structure":
		return true
	default:
		return false
	}
}

func Validate(key string, raw json.RawMessage) error {
	var value *string
	switch key {
	case "multi_page_use_season_structure", "collection_use_season_structure", "bangumi_use_season_structure":
		var flag *bool
		if json.Unmarshal(raw, &flag) != nil || flag == nil {
			return fmt.Errorf("%s 必须是布尔值", key)
		}
		return nil
	default:
		if json.Unmarshal(raw, &value) != nil || value == nil || len(*value) > 4096 {
			return fmt.Errorf("%s 必须是有效的模板字符串", key)
		}
	}
	switch key {
	case "collection_folder_mode":
		if *value != "unified" && *value != "separate" && *value != "up_seasonal" {
			return fmt.Errorf("无效的合集目录模式")
		}
	case "time_format":
		_, err := formatTime(time.Time{}, *value)
		return err
	default:
		if _, err := compile(*value); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		isFile := key == "page_name" || key == "multi_page_name" || key == "collection_unified_name" || key == "bangumi_name"
		if isFile && hasLiteralSeparator(*value) {
			return fmt.Errorf("%s 文件名中不能包含目录分隔符", key)
		}
		if !strings.Contains(*value, "{{") {
			_, err := renderPath(*value, nil, !isFile)
			return err
		}
	}
	return nil
}

func hasLiteralSeparator(pattern string) bool {
	for {
		literal, rest, found := strings.Cut(pattern, "{{")
		if strings.ContainsAny(literal, "/\\") {
			return true
		}
		if !found {
			return false
		}
		_, pattern, _ = strings.Cut(rest, "}}")
	}
}

func (s Settings) text(key string) string {
	var text string
	_ = json.Unmarshal(s[key], &text)
	return text
}

func (s Settings) enabled(key string) bool {
	var enabled bool
	_ = json.Unmarshal(s[key], &enabled)
	return enabled
}

type Media struct {
	VideoID, SourceID, PID, Episode, Season                  int
	Title, PageTitle, Author, BVID, Series, EpisodeID        string
	CollectionTitle, CollectionCover, SeriesID               string
	MultiPage, Collection, Bangumi, Flat                     bool
	EpisodeVariant                                           bool
	Chapter                                                  bool
	CollectionAggregate                                      bool
	CollectionMID                                            int64
	SubmissionGroup                                          bool
	SubmissionMID                                            int64
	SubmissionSeason, SubmissionEpisode                      int
	SubmissionAuthor, SubmissionSeasonTitle, SubmissionCover string
	Published, Favorited                                     time.Time
	Category                                                 int32
	UpperID                                                  int64
	Resolution                                               string
}

type Layout struct {
	Path, SeriesDir, SeasonDir string
}

func (s Settings) Resolve(root string, m Media, ext string) (string, error) {
	layout, err := s.ResolveLayout(root, m, ext)
	return layout.Path, err
}

func (s Settings) ResolveLayout(root string, m Media, ext string) (Layout, error) {
	var result Layout
	submissionGroup := m.SubmissionGroup && s.SubmissionSeasonal()
	aggregate := m.CollectionAggregate || submissionGroup
	if submissionGroup {
		m.Season, m.Episode = m.SubmissionSeason, m.SubmissionEpisode
		m.Author, m.CollectionMID = m.SubmissionAuthor, m.SubmissionMID
		m.Series = m.SubmissionSeasonTitle
	}
	episode, season := max(1, m.Episode), max(1, m.Season)
	layout := s.text("time_format")
	published, err := formatTime(m.Published, layout)
	if err != nil {
		return result, err
	}
	favorited, err := formatTime(m.Favorited, layout)
	if err != nil {
		return result, err
	}
	pid := m.PID
	if m.Bangumi {
		pid = episode
	}
	fields := map[string]any{
		"title": m.Title, "ptitle": m.PageTitle, "show_title": m.Title, "long_title": m.PageTitle,
		"series_title": m.Series, "upper_name": m.Author, "studio": m.Author, "bvid": m.BVID,
		"category": m.Category, "upper_mid": m.UpperID, "resolution": m.Resolution,
		"pid": pid, "pid_pad": fmt.Sprintf("%02d", pid), "episode": episode, "episode_pad": fmt.Sprintf("%02d", episode),
		"season": season, "season_pad": fmt.Sprintf("%02d", season), "is_multi_page": m.MultiPage,
		"pubtime": published, "fav_time": favorited, "ep_id": m.EpisodeID,
	}
	if !m.Published.IsZero() {
		fields["year"] = m.Published.Year()
	}
	dir := fmt.Sprintf("video-%d", m.VideoID)
	name := fmt.Sprintf("video-%d-P%d", m.VideoID, m.PID)
	templateName := "page_name"
	if m.MultiPage {
		templateName = "multi_page_name"
	}
	if m.Flat {
		dir = ""
	} else if m.Bangumi && (s.text("bangumi_folder_name") != "" || s.enabled("bangumi_use_season_structure")) {
		dir, err = renderPath(s.text("bangumi_folder_name"), fields, true)
		if err != nil {
			return result, err
		}
		if dir == "" || s.enabled("bangumi_use_season_structure") {
			dir = strings.TrimRight(clipBytes(safeComponent(m.Series), 180), ". ")
			if dir == "" || dir == "." || dir == ".." {
				dir = fmt.Sprintf("video-%d", m.VideoID)
			}
		}
	} else if m.Bangumi && m.SourceID > 0 {
		dir = fmt.Sprintf("bangumi-%d", m.SourceID)
	} else if aggregate {
		dir = ""
	} else if rendered, err := renderPath(s.text("video_name"), fields, true); err != nil {
		return result, err
	} else if rendered != "" {
		dir = rendered
	}
	collectionMode := s.text("collection_folder_mode")
	unified := m.Collection && s.CollectionUnified()
	switch {
	case m.Bangumi:
		templateName = "bangumi_name"
		if !m.Flat {
			result.SeriesDir = filepath.Join(root, dir)
		}
		if !m.Flat && (s.text("folder_structure") != "" || s.enabled("bangumi_use_season_structure") ||
			m.SourceID > 0 && s.text("bangumi_folder_name") == "") {
			seasonDir, err := renderPath(s.text("folder_structure"), fields, true)
			if err != nil {
				return result, err
			}
			if seasonDir == "" || s.enabled("bangumi_use_season_structure") {
				seasonDir = fmt.Sprintf("Season %02d", season)
			}
			dir = filepath.Join(dir, seasonDir)
			result.SeasonDir = filepath.Join(root, dir)
		}
	case aggregate:
		templateName = "collection_unified_name"
		name = fmt.Sprintf("S%02dE%02d - %s", season, episode, m.Title)
		if m.Chapter && m.PageTitle != "" && m.PageTitle != m.Title {
			name += " - " + m.PageTitle
		}
		name = strings.TrimRight(clipBytes(safeComponent(name), 180), ". ")
		fields["upper_mid"] = m.CollectionMID
		if !m.Flat {
			author := strings.TrimRight(clipBytes(safeComponent(m.Author), 170), ". ")
			if author == "" || author == "." || author == ".." {
				author = fmt.Sprintf("UP_%d", m.CollectionMID)
			}
			title := author
			if !strings.HasSuffix(title, "合集") {
				title += "合集"
			}
			dir = filepath.Join(author, title)
			result.SeriesDir = filepath.Join(root, dir)
			dir = filepath.Join(dir, fmt.Sprintf("Season %02d", season))
			result.SeasonDir = filepath.Join(root, dir)
		}
	case unified:
		dir, templateName = "", "collection_unified_name"
		if !m.Flat && (s.enabled("collection_use_season_structure") || collectionMode == "up_seasonal") {
			dir = fmt.Sprintf("Season %02d", season)
			result.SeriesDir = root
			result.SeasonDir = filepath.Join(root, dir)
		}
	case !m.Flat && m.MultiPage:
		result.SeriesDir = filepath.Join(root, dir)
		if s.enabled("multi_page_use_season_structure") {
			dir = filepath.Join(dir, "Season 01")
			result.SeasonDir = filepath.Join(root, dir)
		}
	}
	rendered, err := renderPath(s.text(templateName), fields, false)
	if err != nil {
		return result, err
	}
	if rendered != "" {
		name = rendered
		if m.Bangumi && m.EpisodeVariant {
			// Alternate releases share the catalog episode number and need distinct files.
			suffix := fmt.Sprintf("-video-%d", m.VideoID)
			if episodeID := safeComponent(m.EpisodeID); episodeID != "" {
				suffix = "-ep" + clipBytes(episodeID, 32)
			}
			name = strings.TrimRight(clipBytes(name, 180-len(suffix)), ". ") + suffix
		}
	}
	result.Path = filepath.Join(root, dir, name+ext)
	if !filepath.IsLocal(result.Path) {
		return result, fmt.Errorf("命名结果超出媒体目录")
	}
	return result, nil
}

func (s Settings) Overlay(values Settings) Settings {
	next := make(Settings, len(s)+len(values))
	maps.Copy(next, s)
	maps.Copy(next, values)
	return next
}

func (s Settings) CollectionUnified() bool {
	mode := s.text("collection_folder_mode")
	return mode == "unified" || mode == "up_seasonal"
}

func (s Settings) SubmissionSeasonal() bool {
	return s.text("collection_folder_mode") == "up_seasonal"
}

func (s Settings) ChapterSeason(m Media) bool {
	return !m.Flat && !m.Bangumi && !m.CollectionAggregate && !(m.Collection && s.CollectionUnified()) &&
		s.enabled("multi_page_use_season_structure")
}

func (s Settings) ChapterFilename(m Media, number int, title, ext string) (string, error) {
	m.MultiPage, m.Flat, m.Collection = true, true, false
	m.PID, m.Episode, m.Season, m.PageTitle = number, number, 1, title
	if s.text("multi_page_name") == "" {
		base := fmt.Sprintf("S01E%02d - %s", number, safeComponent(title))
		return strings.TrimRight(clipBytes(base, 180), ". ") + ext, nil
	}
	path, err := s.Resolve(".", m, ext)
	return filepath.Base(path), err
}
