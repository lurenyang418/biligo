package server

import (
	"errors"
	"net/http"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) databaseStatus(c *gin.Context) {
	status, err := s.db.Status(c.Request.Context())
	if err != nil {
		s.logger.Error("read database status", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取数据库状态")
		return
	}
	biliOK(c, status)
}

func (s *Server) databaseBackups(c *gin.Context) {
	backups, err := s.db.Backups(c.Request.Context())
	if err != nil {
		s.logger.Error("list database backups", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取数据库备份列表")
		return
	}
	biliOK(c, gin.H{"backups": backups})
}

func (s *Server) databaseMaintenance(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var request struct {
		Action   string  `json:"action"`
		KeepDays *uint32 `json:"keep_days"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		biliError(c, http.StatusBadRequest, "数据库维护请求格式不正确")
		return
	}
	result, err := s.db.Maintain(c.Request.Context(), request.Action)
	switch {
	case err == nil:
		if request.Action == "clear_image_cache" {
			s.images.clear()
		}
		biliOK(c, result)
	case errors.Is(err, database.ErrMaintenanceAction):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, database.ErrFileLogsUnavailable):
		biliError(c, http.StatusNotImplemented, err.Error())
	default:
		s.logger.Error("database maintenance", "action", request.Action, "error", err)
		biliError(c, http.StatusInternalServerError, "数据库维护失败")
	}
}
