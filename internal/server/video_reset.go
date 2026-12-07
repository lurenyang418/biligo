package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) resetVideo(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的视频 ID")
		return
	}
	result, err := s.db.ResetVideo(c.Request.Context(), int32(id), c.Query("force") == "true")
	s.videoResetResponse(c, result, err)
}

func (s *Server) resetVideos(c *gin.Context) {
	var query database.VideoListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		biliError(c, http.StatusBadRequest, "无效的视频筛选条件")
		return
	}
	result, err := s.db.ResetVideos(c.Request.Context(), query)
	s.videoResetResponse(c, result, err)
}

func (s *Server) videoResetResponse(c *gin.Context, result any, err error) {
	switch {
	case err == nil:
		biliOK(c, result)
	case errors.Is(err, sql.ErrNoRows):
		biliError(c, http.StatusNotFound, "视频记录不存在")
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, database.ErrVideoStatusEdit):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrVideoDownloadActive):
		biliError(c, http.StatusConflict, err.Error())
	default:
		s.logger.Error("reset video download status", "error", err)
		biliError(c, http.StatusInternalServerError, "无法更新视频下载状态")
	}
}

func (s *Server) updateVideoStatus(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的视频 ID")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	var edits *database.VideoStatusEdit
	if err := c.ShouldBindJSON(&edits); err != nil || edits == nil {
		biliError(c, http.StatusBadRequest, "无效的状态更新请求")
		return
	}
	result, err := s.db.EditVideoStatus(c.Request.Context(), int32(id), *edits)
	s.videoResetResponse(c, result, err)
}

func (s *Server) resetSpecificTasks(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var request *database.SpecificTaskReset
	if err := c.ShouldBindJSON(&request); err != nil || request == nil {
		biliError(c, http.StatusBadRequest, "无效的批量重置请求")
		return
	}
	result, err := s.db.ResetSpecificTasks(c.Request.Context(), *request)
	s.videoResetResponse(c, result, err)
}
