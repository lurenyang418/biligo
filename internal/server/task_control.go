package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) taskControlStatus(c *gin.Context) {
	state, err := s.db.TaskControlState(c.Request.Context())
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取任务状态")
		return
	}
	message := "任务空闲"
	switch {
	case state.Paused:
		message = "任务已暂停"
	case state.Scanning:
		message = "正在扫描中"
	}
	biliOK(c, gin.H{"is_paused": state.Paused, "is_scanning": state.Scanning, "message": message})
}
func (s *Server) pauseTasks(c *gin.Context) {
	if err := s.db.SetTasksPaused(c.Request.Context(), true); err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法暂停任务")
		return
	}
	biliOK(c, gin.H{"success": true, "is_paused": true, "message": "已暂停扫描和下载任务"})
}
func (s *Server) resumeTasks(c *gin.Context) {
	if _, err := s.db.ScheduleConfiguredSourceScans(c.Request.Context(), time.Now(), s.cfg.FavoriteScanInterval, s.cfg.ScanIntervalOverride, true); err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法恢复扫描和下载任务")
		return
	}
	biliOK(c, gin.H{"success": true, "is_paused": false, "message": "已恢复扫描和下载任务"})
}

func (s *Server) setSourceEnabled(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	var data struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&data); err != nil || data.Enabled == nil {
		biliError(c, http.StatusBadRequest, "缺少来源启用状态")
		return
	}
	if err := s.db.SetSourceEnabled(c.Request.Context(), kind, id, *data.Enabled); err != nil {
		sourceControlError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "source_id": id, "source_type": kind, "enabled": *data.Enabled, "message": "来源状态已更新"})
}

func scanSourceID(c *gin.Context) (database.ScanSourceKind, int32, bool) {
	var kind database.ScanSourceKind
	if len(c.Params) == 2 {
		kind = database.ScanSourceKind(c.Params[0].Value)
	}
	if !kind.Supported() {
		biliError(c, http.StatusNotImplemented, "此来源类型尚未迁移")
		return "", 0, false
	}
	id, err := strconv.ParseInt(c.Params[1].Value, 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的来源 ID")
		return "", 0, false
	}
	return kind, int32(id), true
}

func sourceControlError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusNotFound, "未找到视频来源")
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, database.ErrSourceDeletionQueued):
		biliError(c, http.StatusConflict, err.Error())
	default:
		biliError(c, http.StatusInternalServerError, "无法更新视频来源")
	}
}

func (s *Server) updateFavoritePolicy(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var policy database.FavoritePolicy
	if err := c.ShouldBindJSON(&policy); err != nil {
		biliError(c, http.StatusBadRequest, "来源筛选格式不正确")
		return
	}
	if _, err := policy.Matcher(); err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.SetSourcePolicy(c.Request.Context(), kind, id, policy); err != nil {
		sourceControlError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "source_id": id, "source_type": kind, "blacklist_count": len(policy.Blacklist),
		"whitelist_count": len(policy.Whitelist), "message": "来源筛选已更新"})
}

func (s *Server) getFavoritePolicy(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	policy, err := s.db.ReadSourcePolicy(c.Request.Context(), kind, id)
	if err != nil {
		sourceControlError(c, err)
		return
	}
	type reply struct {
		database.FavoritePolicy
		Success    bool     `json:"success"`
		SourceID   int32    `json:"source_id"`
		SourceType string   `json:"source_type"`
		Keywords   []string `json:"keyword_filters"`
	}
	biliOK(c, reply{policy, true, id, string(kind), []string{}})
}

func (s *Server) validateFavoriteRegex(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var request struct {
		Pattern string `json:"pattern"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		biliError(c, http.StatusBadRequest, "正则表达式格式不正确")
		return
	}
	_, err := (database.FavoritePolicy{Blacklist: []string{request.Pattern}, CaseSensitive: true}).Matcher()
	var message any
	if err != nil {
		message = err.Error()
	}
	biliOK(c, gin.H{"valid": err == nil, "pattern": request.Pattern, "error": message})
}
