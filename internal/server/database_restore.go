package server

import (
	"errors"
	"io"
	"net/http"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) restoreDatabase(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var request struct {
		BackupFile string `json:"backup_file"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		biliError(c, http.StatusBadRequest, "恢复请求格式不正确")
		return
	}
	name, err := s.db.StageRestore(c.Request.Context(), request.BackupFile)
	s.restoreResponse(c, name, err)
}

func (s *Server) uploadDatabaseRestore(c *gin.Context) {
	// Allow multipart headers in addition to the independently capped file.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, database.MaxRestoreUploadBytes+(64<<10))
	reader, err := c.Request.MultipartReader()
	if err != nil {
		biliError(c, http.StatusBadRequest, "请使用 multipart 表单上传数据库备份")
		return
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			biliError(c, http.StatusBadRequest, "未收到 file 字段")
			return
		}
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				s.restoreResponse(c, "", err)
			} else {
				biliError(c, http.StatusBadRequest, "无法读取上传数据")
			}
			return
		}
		if part.FormName() == "file" {
			// ImportRestore caps the stream directly and cleans up partial files.
			// The request body is closed by net/http.
			name, err := s.db.ImportRestore(c.Request.Context(), part)
			s.restoreResponse(c, name, err)
			return
		}
		if err := part.Close(); err != nil {
			biliError(c, http.StatusBadRequest, "无法读取上传数据")
			return
		}
	}
}

func (s *Server) restoreResponse(c *gin.Context, name string, err error) {
	var limit *http.MaxBytesError
	switch {
	case err == nil:
		biliOK(c, gin.H{"success": true, "message": "已安排恢复，重启后生效", "backup_name": name, "restart_required": true})
	case errors.Is(err, database.ErrRestoreTooLarge), errors.As(err, &limit):
		biliError(c, http.StatusRequestEntityTooLarge, database.ErrRestoreTooLarge.Error())
	case errors.Is(err, database.ErrInvalidRestore):
		biliError(c, http.StatusBadRequest, database.ErrInvalidRestore.Error())
	case errors.Is(err, database.ErrRestorePending):
		biliError(c, http.StatusConflict, err.Error())
	case errors.Is(err, database.ErrCatalogReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	default:
		s.logger.Error("stage database restore", "error", err)
		biliError(c, http.StatusInternalServerError, "无法安排数据库恢复")
	}
}
