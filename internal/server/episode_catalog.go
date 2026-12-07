package server

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) bangumiSeasons(c *gin.Context) {
	seasons, err := s.bili.BangumiSeasons(c.Request.Context(), strings.TrimSpace(c.Param("param")))
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "data": seasons})
}

func (s *Server) pugvCourses(c *gin.Context) {
	uid := strings.TrimSpace(c.Query("up_id"))
	courses, err := s.bili.PugvCourses(c.Request.Context(), uid)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "up_id": uid, "data": courses})
}

func (s *Server) bangumiSourceChoices(c *gin.Context) {
	items, err := s.db.BangumiSourceChoices(c.Request.Context())
	if err != nil {
		s.logger.Error("read bangumi sources", "error", err)
		biliError(c, http.StatusServiceUnavailable, "无法读取番剧来源")
		return
	}
	biliOK(c, gin.H{"success": true, "bangumi_sources": items, "total_count": len(items)})
}
