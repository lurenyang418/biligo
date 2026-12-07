package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

const intervalOverrideMessage = "扫描间隔由 BILIGO_FAVORITE_SCAN_INTERVAL 设置"

func (s *Server) getSetting(c *gin.Context) {
	item, err := s.db.Setting(c.Request.Context(), c.Param("param"))
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, item)
}

func (s *Server) setSetting(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var request struct {
		Value json.RawMessage `json:"value"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Value) == 0 {
		biliError(c, http.StatusBadRequest, "缺少有效的配置值")
		return
	}
	key := c.Param("param")
	if key == "interval" && s.cfg.ScanIntervalOverride {
		biliError(c, http.StatusConflict, intervalOverrideMessage)
		return
	}
	if _, err := s.db.SaveSettings(c.Request.Context(), map[string]json.RawMessage{key: request.Value}); err != nil {
		settingError(c, err)
		return
	}
	s.getSetting(c)
}

func (s *Server) setSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var request struct {
		Items map[string]json.RawMessage `json:"items"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Items) == 0 {
		biliError(c, http.StatusBadRequest, "缺少有效的配置项")
		return
	}
	if _, changeInterval := request.Items["interval"]; changeInterval && s.cfg.ScanIntervalOverride {
		biliError(c, http.StatusConflict, intervalOverrideMessage)
		return
	}
	at, err := s.db.SaveSettings(c.Request.Context(), request.Items)
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "message": "配置批量更新成功", "reloaded_at": at})
}

func (s *Server) settingHistory(c *gin.Context) {
	key := c.Query("key")
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if err != nil || limit < 0 || len(key) > 100 {
		biliError(c, http.StatusBadRequest, "无效的配置历史查询")
		return
	}
	changes, err := s.db.SettingHistory(c.Request.Context(), key, min(limit, 500))
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, gin.H{"changes": changes, "total": len(changes)})
}

func settingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusBadRequest, "配置项不存在")
	case errors.Is(err, database.ErrSettingValue):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrSettingUnsupported):
		biliError(c, http.StatusNotImplemented, err.Error())
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	default:
		biliError(c, http.StatusInternalServerError, "无法访问配置")
	}
}

func (s *Server) getConfig(c *gin.Context) {
	ctx := c.Request.Context()
	values, err := s.db.PublicSettings(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	interval, err := s.db.ScanInterval(ctx, s.cfg.FavoriteScanInterval, s.cfg.ScanIntervalOverride)
	if err != nil {
		settingError(c, err)
		return
	}

	proxy, err := s.db.NetworkProxy(ctx)
	if err != nil && !errors.Is(err, database.ErrSettingValue) {
		settingError(c, err)
		return
	}
	nfo, err := s.db.NFOOptions(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	downloadSettings, err := s.db.DownloadSettings(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	rate, err := s.db.BiliRequestRate(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	skipBangumiPreview, err := s.db.SkipBangumiPreview(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	strategy, err := s.db.ScanStrategy(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	result := gin.H{
		"rate_limit": rate.Limit, "rate_duration": rate.Window.Milliseconds(),
		"proxy":                      proxy,
		"interval":                   int64(interval / time.Second),
		"scan_deleted_videos":        false,
		"skip_bangumi_preview":       skipBangumiPreview,
		"submission_scan_batch_size": strategy.BatchSize, "submission_adaptive_scan": strategy.Adaptive,
		"submission_adaptive_max_hours": strategy.MaxHours,
		"bind_address":                  s.cfg.Address,
		"ffmpeg_path":                   os.Getenv("BILIGO_FFMPEG_PATH"),
		"video_name":                    "", "page_name": "", "folder_structure": "", "time_format": "",
		"parallel_download_enabled": downloadSettings.Parallel, "parallel_download_threads": downloadSettings.Threads,
		"concurrent_video": downloadSettings.Videos, "concurrent_page": downloadSettings.Pages,
		"parallel_download_use_aria2": false,
		"nfo_time_type":               nfo.TimeType, "nfo_include_genre": nfo.IncludeGenre,
	}
	for key, value := range values {
		result[key] = value
	}
	danmaku, err := s.db.DanmakuPolicy(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	for key, value := range danmaku.Settings() {
		result[key] = value
	}
	layout, err := s.db.DanmakuLayout(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	for key, value := range layout.Settings() {
		result[key] = value
	}
	names, err := s.db.NamingSettings(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	for key, raw := range names {
		if json.Valid(raw) {
			result[key] = raw
		}
	}
	filter, err := s.db.GlobalStreamFilter(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	if filter != nil {
		result["video_max_quality"], result["video_min_quality"] = filter.VideoMaxQuality, filter.VideoMinQuality
		result["audio_max_quality"], result["audio_min_quality"] = filter.AudioMaxQuality, filter.AudioMinQuality
		result["codecs"] = filter.Codecs
		result["no_dolby_video"], result["no_dolby_audio"] = filter.NoDolbyVideo, filter.NoDolbyAudio
		result["no_hdr"], result["no_hires"] = filter.NoHDR, filter.NoHiRes
	}
	biliOK(c, result)
}

func (s *Server) updateConfig(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var fields map[string]json.RawMessage
	if err := c.ShouldBindJSON(&fields); err != nil || fields == nil {
		biliError(c, http.StatusBadRequest, "配置格式不正确")
		return
	}
	if _, changeInterval := fields["interval"]; changeInterval && s.cfg.ScanIntervalOverride {
		biliError(c, http.StatusConflict, intervalOverrideMessage)
		return
	}
	if _, err := s.db.SaveSettings(c.Request.Context(), fields); err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "message": "配置已保存"})
}
