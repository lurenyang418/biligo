package server

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) configMigrationStatus(c *gin.Context) {
	status, err := s.db.ConfigMigrationStatus(c.Request.Context())
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, status)
}

func (s *Server) migrateConfig(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var request *struct {
		DryRun bool `json:"dry_run"`
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil || json.Unmarshal(body, &request) != nil || request == nil {
		biliError(c, http.StatusBadRequest, "配置迁移请求必须是 JSON 对象")
		return
	}
	report, err := s.db.MigrateConfig(c.Request.Context(), request.DryRun)
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, report)
}
