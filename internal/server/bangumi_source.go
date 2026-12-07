package server

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) addBangumi(c *gin.Context, rawID, episodeID string, rawMedia *string, name, path string,
	selected []string, all bool, mergeTarget *int32, options database.FavoriteOptions) {
	ctx := c.Request.Context()
	var source database.EpisodeSourceOptions
	source.All = all
	for _, raw := range selected {
		sid := canonicalEpisodeID(strings.TrimPrefix(strings.TrimSpace(raw), "ss"))
		if sid == "" {
			biliError(c, http.StatusBadRequest, "无效的番剧季度 ID")
			return
		}
		if !slices.Contains(source.Selected, sid) {
			source.Selected = append(source.Selected, sid)
		}
	}
	if rawMedia != nil && strings.TrimSpace(*rawMedia) != "" {
		id := canonicalEpisodeID(strings.TrimPrefix(strings.TrimSpace(*rawMedia), "md"))
		if id == "" {
			biliError(c, http.StatusBadRequest, "无效的番剧媒体 ID")
			return
		}
		source.MediaID = &id
	}
	rawID = strings.TrimSpace(rawID)
	if ep, ok := strings.CutPrefix(rawID, "ep"); ok && episodeID == "" {
		episodeID, rawID = ep, ""
	}
	if rawID != "" {
		source.SeasonID = canonicalEpisodeID(strings.TrimPrefix(rawID, "ss"))
		if source.SeasonID == "" {
			biliError(c, http.StatusBadRequest, "无效的番剧季度 ID")
			return
		}
	} else if episodeID != "" {
		id, err := s.bili.ResolveBangumiEpisode(ctx, strings.TrimPrefix(strings.TrimSpace(episodeID), "ep"))
		if err != nil {
			respondBiliError(c, err)
			return
		}
		source.SeasonID = id
	} else if len(source.Selected) != 0 {
		source.SeasonID = source.Selected[0]
	}
	if source.SeasonID == "" {
		biliError(c, http.StatusBadRequest, "请提供番剧季度或分集 ID")
		return
	}
	name = strings.TrimSpace(name)
	if mergeTarget != nil {
		if *mergeTarget <= 0 {
			biliError(c, http.StatusBadRequest, "无效的合并目标 ID")
			return
		}
		if all {
			seasons, err := s.bili.BangumiSeasons(ctx, source.SeasonID)
			if err != nil {
				respondBiliError(c, err)
				return
			}
			for _, season := range seasons {
				if !slices.Contains(source.Selected, season.ID) {
					source.Selected = append(source.Selected, season.ID)
				}
			}
		} else if len(source.Selected) == 0 {
			source.Selected = []string{source.SeasonID}
		}
		if err := s.db.MergeBangumi(ctx, *mergeTarget, name, path, source); err != nil {
			sourceControlError(c, err)
			return
		}
		biliOK(c, gin.H{"success": true, "source_type": "bangumi", "source_id": *mergeTarget, "message": "番剧季度已合并"})
		return
	}
	if name == "" {
		name = "番剧 " + source.SeasonID
	}
	id, err := s.db.CreateBangumi(ctx, name, path, source, options)
	switch {
	case errors.Is(err, database.ErrBangumiExists):
		biliError(c, http.StatusConflict, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusNotFound, "未找到番剧来源")
	case err != nil:
		s.logger.Error("create bangumi source", "error", err)
		sourceControlError(c, err)
	default:
		biliOK(c, gin.H{"success": true, "source_type": "bangumi", "source_id": id, "message": "番剧已添加，扫描任务已入队"})
	}
}

func canonicalEpisodeID(value string) string {
	id, err := strconv.ParseUint(value, 10, 63)
	if err != nil || id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}
