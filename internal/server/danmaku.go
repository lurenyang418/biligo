package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) refreshDanmaku(allPages bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("param"), 10, 32)
		if err != nil || id <= 0 {
			biliError(c, http.StatusBadRequest, "无效的视频或分 P ID")
			return
		}
		queued, err := s.db.QueueDanmaku(c.Request.Context(), int32(id), allPages)
		switch {
		case errors.Is(err, database.ErrCatalogReadOnly):
			biliError(c, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, sql.ErrNoRows):
			biliError(c, http.StatusNotFound, "未找到已下载且可刷新弹幕的分 P")
		case err != nil:
			s.logger.Error("queue danmaku refresh", "error", err)
			biliError(c, http.StatusInternalServerError, "无法提交弹幕刷新任务")
		default:
			biliOK(c, gin.H{"success": true, "refreshed_pages": queued, "message": "弹幕刷新任务已入队"})
		}
	}
}
