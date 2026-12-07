package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) createVideoSource(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var request struct {
		Type                string   `json:"source_type"`
		ID                  string   `json:"source_id"`
		Name                string   `json:"name"`
		Path                string   `json:"path"`
		UploaderID          string   `json:"up_id"`
		CollectionType      string   `json:"collection_type"`
		CollectionCover     *string  `json:"cover"`
		CollectionAggregate bool     `json:"collection_aggregate_enabled"`
		SelectedVideos      []string `json:"selected_videos"`
		UseDynamic          bool     `json:"use_dynamic_api"`
		MediaID             *string  `json:"media_id"`
		EpisodeID           string   `json:"ep_id"`
		AllSeasons          bool     `json:"download_all_seasons"`
		SelectedSeasons     []string `json:"selected_seasons"`
		MergeTarget         *int32   `json:"merge_to_source_id"`
		database.FavoriteOptions
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		biliError(c, http.StatusBadRequest, "视频来源格式不正确")
		return
	}
	kind := database.ScanSourceKind(request.Type)
	if !kind.Supported() {
		biliError(c, http.StatusNotImplemented, "此来源类型尚未迁移")
		return
	}
	if s.db.ReadOnly {
		biliError(c, http.StatusServiceUnavailable, database.ErrCatalogReadOnly.Error())
		return
	}
	policy := request.FavoritePolicy
	if policy.Blacklist == nil && policy.Whitelist == nil && len(request.Keywords) != 0 {
		if request.KeywordMode != nil && *request.KeywordMode == "whitelist" {
			policy.Whitelist = request.Keywords
		} else {
			policy.Blacklist = request.Keywords
		}
		policy.CaseSensitive = true
	}
	if _, err := policy.Matcher(); err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}

	path, ok := destinationPath(s.cfg.MediaDir, strings.TrimSpace(request.Path))
	if !ok && !(kind == database.BangumiKind && request.MergeTarget != nil && strings.TrimSpace(request.Path) == "") {
		biliError(c, http.StatusBadRequest, "保存路径必须位于 BILIGO_MEDIA_DIR 内")
		return
	}
	ctx := c.Request.Context()
	var localID int32
	var err error
	request.FavoritePolicy = policy
	label := "收藏夹"
	switch kind {
	case database.WatchLaterKind:
		label = "稍后再看"
		authenticated, credentialErr := s.db.HasCredential(ctx)
		if credentialErr != nil {
			biliError(c, http.StatusServiceUnavailable, "无法读取 B 站登录状态")
			return
		}
		if !authenticated {
			biliError(c, http.StatusBadRequest, "请先登录 B 站后添加稍后再看")
			return
		}
		localID, err = s.db.CreateWatchLater(ctx, path, request.FavoriteOptions)
	case database.CollectionKind:
		label = "合集"
		collectionType := bilibili.CollectionSeason
		switch request.CollectionType {
		case "", "season":
		case "series":
			collectionType = bilibili.CollectionSeries
		default:
			biliError(c, http.StatusBadRequest, "无效的合集类型")
			return
		}
		mid, midErr := strconv.ParseInt(strings.TrimSpace(request.UploaderID), 10, 64)
		sid, sidErr := strconv.ParseInt(strings.TrimSpace(request.ID), 10, 64)
		ref := bilibili.CollectionRef{MID: mid, SID: sid, Type: collectionType}
		if midErr != nil || sidErr != nil || !ref.Valid() {
			biliError(c, http.StatusBadRequest, "无效的合集或 UP 主 ID")
			return
		}
		name := strings.TrimSpace(request.Name)
		if name == "" {
			name = "合集 " + strconv.FormatInt(sid, 10)
		}
		collection := database.CollectionOptions{Ref: ref, Cover: request.CollectionCover, Aggregate: request.CollectionAggregate}
		localID, err = s.db.CreateCollection(ctx, name, path, collection, request.FavoriteOptions)
	case database.SubmissionKind:
		label = "UP 主投稿"
		uid, parseErr := strconv.ParseInt(strings.TrimSpace(request.ID), 10, 64)
		if parseErr != nil || uid <= 0 {
			biliError(c, http.StatusBadRequest, "无效的 UP 主 ID")
			return
		}
		selected, selectErr := normalizeSubmissionSelection(request.SelectedVideos)
		if selectErr != nil {
			biliError(c, http.StatusBadRequest, selectErr.Error())
			return
		}
		name := strings.TrimSpace(request.Name)
		if name == "" {
			name = "UP 主 " + strconv.FormatInt(uid, 10)
		}
		submission := database.SubmissionOptions{UID: uid, Selected: selected, UseDynamic: request.UseDynamic}
		localID, err = s.db.CreateSubmission(ctx, name, path, submission, request.FavoriteOptions)
	case database.PugvKind:
		label = "课程"
		season := canonicalEpisodeID(strings.TrimPrefix(strings.TrimSpace(request.ID), "ss"))
		if season == "" {
			biliError(c, http.StatusBadRequest, "请提供有效的课程 Season ID")
			return
		}
		var episode *string
		if request.EpisodeID != "" {
			ep := canonicalEpisodeID(strings.TrimPrefix(strings.TrimSpace(request.EpisodeID), "ep"))
			if ep == "" {
				biliError(c, http.StatusBadRequest, "无效的课时 ID")
				return
			}
			episode = &ep
		}
		name := strings.TrimSpace(request.Name)
		if name == "" {
			name = "课程 " + season
		}
		localID, err = s.db.CreatePugv(ctx, name, path, season, episode, request.FavoriteOptions)
	case database.BangumiKind:
		s.addBangumi(c, request.ID, request.EpisodeID, request.MediaID, request.Name, path,
			request.SelectedSeasons, request.AllSeasons, request.MergeTarget, request.FavoriteOptions)
		return
	default:
		id, parseErr := strconv.ParseInt(strings.TrimSpace(request.ID), 10, 64)
		if parseErr != nil || id <= 0 {
			biliError(c, http.StatusBadRequest, "无效的收藏夹 ID")
			return
		}
		name := strings.TrimSpace(request.Name)
		if name == "" || name == "默认收藏夹" {
			if cred, err := s.db.Credential(ctx); err == nil {
				if folder, err := s.bili.Favorite(ctx, cred, id); err == nil {
					name = folder.Title
				}
			}
			if name == "" {
				name = "收藏夹 " + strconv.FormatInt(id, 10)
			}
		}
		localID, err = s.db.CreateFavorite(ctx, id, name, path, request.FavoriteOptions)
	}
	switch {
	case errors.Is(err, database.ErrFavoriteExists), errors.Is(err, database.ErrWatchLaterExists), errors.Is(err, database.ErrCollectionExists), errors.Is(err, database.ErrSubmissionExists), errors.Is(err, database.ErrPugvExists):
		biliError(c, http.StatusConflict, err.Error())
	case err != nil:
		s.logger.Error("create video source", "type", kind, "error", err)
		biliError(c, http.StatusInternalServerError, "无法添加"+label)
	default:
		biliOK(c, gin.H{"success": true, "message": label + "已添加，扫描任务已入队", "source_id": localID, "source_type": kind})
	}
}

func destinationPath(root, path string) (string, bool) {
	if path == "" || root == "" {
		return "", false
	}
	if !filepath.IsAbs(path) {
		return filepath.Clean(path), filepath.IsLocal(path)
	}
	dir, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

func (s *Server) refreshCatalog(c *gin.Context) {
	total, err := s.db.ScheduleConfiguredSourceScans(c.Request.Context(), time.Now(), s.cfg.FavoriteScanInterval, s.cfg.ScanIntervalOverride, true)
	switch {
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case err != nil:
		s.logger.Error("queue catalog refresh", "error", err)
		biliError(c, http.StatusInternalServerError, "无法提交扫描任务")
	default:
		message := "视频来源扫描任务已入队"
		if total == 0 {
			message = "没有已启用的视频来源"
		}
		biliOK(c, gin.H{"success": true, "message": message, "is_paused": false})
	}
}
