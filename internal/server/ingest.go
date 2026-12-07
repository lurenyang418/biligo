package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) ingests(recent bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var params struct {
			Limit *uint `form:"limit"`
		}
		if err := c.ShouldBindQuery(&params); err != nil {
			biliError(c, http.StatusBadRequest, "无效的入库查询条件")
			return
		}
		limit := 10
		if params.Limit != nil {
			limit = int(max(1, min(*params.Limit, 100)))
		}
		items, err := s.db.Ingests(c.Request.Context(), recent, limit)
		if err != nil {
			s.logger.Error("read ingest history", "error", err)
			biliError(c, http.StatusServiceUnavailable, "无法读取入库记录")
			return
		}
		biliOK(c, gin.H{"items": items})
	}
}
