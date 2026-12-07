package server

import (
	"net/http"
	"time"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) readConfigValidation(c *gin.Context) (database.SettingsValidation, bool) {
	report, err := s.db.ValidateSettings(c.Request.Context(), s.cfg.ScanIntervalOverride, s.cfg.AuthToken != "")
	if err != nil {
		s.logger.Error("validate stored settings", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取配置以进行校验")
		return report, false
	}
	return report, true
}

func (s *Server) validateConfig(c *gin.Context) {
	if report, ok := s.readConfigValidation(c); ok {
		biliOK(c, report)
	}
}

func (s *Server) reloadConfig(legacy bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		report, ok := s.readConfigValidation(c)
		if !ok {
			return
		}
		if !report.Valid {
			biliError(c, http.StatusBadRequest, "现有配置未通过校验，请查看配置校验结果")
			return
		}
		// Runtime settings are read from SQLite at their point of use.
		// Reload verifies that snapshot and records a successful explicit reload.
		now := time.Now().UTC()
		s.lastConfigReload.Store(now.UnixMilli())
		if legacy {
			biliOK(c, true)
			return
		}
		biliOK(c, gin.H{"success": true, "message": "已重新读取并校验数据库配置", "reloaded_at": now.Format(time.RFC3339Nano)})
	}
}

func (s *Server) configReloadStatus(c *gin.Context) {
	var lastReload *string
	if millis := s.lastConfigReload.Load(); millis != 0 {
		stamp := time.UnixMilli(millis).UTC().Format(time.RFC3339Nano)
		lastReload = &stamp
	}
	biliOK(c, gin.H{"enabled": true, "last_reload": lastReload, "pending_changes": 0})
}
