package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) queuePageDownload(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的分 P ID")
		return
	}
	task, err := s.db.QueuePageDownload(c.Request.Context(), int32(id))
	switch {
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusNotFound, "未找到可下载的视频分 P")
	case errors.Is(err, database.ErrDownloadUnavailable):
		biliError(c, http.StatusConflict, err.Error())
	case err != nil:
		s.logger.Error("enqueue media download", "error", err)
		biliError(c, http.StatusInternalServerError, "无法提交下载任务")
	default:
		biliOK(c, gin.H{"success": true, "task_id": task, "message": "下载已入队"})
	}
}

func (s *Server) downloadsProgress(c *gin.Context) {
	items, err := s.db.ActivePageDownloads(c.Request.Context())
	if err != nil {
		s.logger.Error("read download progress", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取下载进度")
		return
	}
	biliOK(c, items)
}

func (s *Server) pageDownloadState(c *gin.Context) {
	if s.db.ReadOnly {
		biliError(c, http.StatusServiceUnavailable, database.ErrCatalogReadOnly.Error())
		return
	}
	state, err := s.db.PageDownloadState(c.Request.Context(), c.Param("param"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusNotFound, "未找到此下载任务")
	case err != nil:
		s.logger.Error("read download task", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取下载状态")
	default:
		biliOK(c, state)
	}
}
