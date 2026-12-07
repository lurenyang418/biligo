package server

import (
	"errors"
	"net/http"
	"strings"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) resetSourcePath(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var request struct {
		Path  string `json:"new_path"`
		Move  bool   `json:"apply_rename_rules"`
		Clean bool   `json:"clean_empty_folders"`
	}
	request.Move, request.Clean = true, true
	if err := c.ShouldBindJSON(&request); err != nil {
		biliError(c, http.StatusBadRequest, "无效的路径重设请求")
		return
	}
	result, err := s.db.ResetSourcePath(c.Request.Context(), kind, id, s.cfg.MediaDir,
		strings.TrimSpace(request.Path), request.Move, request.Clean)
	switch {
	case errors.Is(err, database.ErrSourcePath):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrSourcePathConflict):
		biliError(c, http.StatusConflict, database.ErrSourcePathConflict.Error())
	case errors.Is(err, database.ErrVideoDownloadActive):
		biliError(c, http.StatusConflict, err.Error())
	case err != nil:
		sourceControlError(c, err)
	default:
		message := "视频源路径已更新"
		if result.Retained > 0 {
			message += "，部分原文件因共享或清理失败仍保留"
		}
		biliOK(c, struct {
			database.SourcePathReset
			Success    bool                    `json:"success"`
			SourceID   int32                   `json:"source_id"`
			SourceType database.ScanSourceKind `json:"source_type"`
			Message    string                  `json:"message"`
		}{SourcePathReset: result, Success: true, SourceID: id, SourceType: kind, Message: message})
	}
}
