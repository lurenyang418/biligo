package server

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func (s *Server) dashboard(c *gin.Context) {
	ctx := c.Request.Context()
	interval, err := s.db.ScanInterval(ctx, s.cfg.FavoriteScanInterval, s.cfg.ScanIntervalOverride)
	if err != nil {
		s.logger.Error("read scan interval", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取扫描配置")
		return
	}
	result, err := s.db.Dashboard(ctx, time.Now(), interval > 0)
	if err != nil {
		s.logger.Error("read dashboard", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取仪表盘数据")
		return
	}
	biliOK(c, result)
}
