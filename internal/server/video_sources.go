package server

import (
	"errors"
	"net/http"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) videoSources(c *gin.Context) {
	sources, err := s.db.ListVideoSources(c.Request.Context())
	switch {
	case errors.Is(err, database.ErrVideoSourceSchema):
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: "database source schema is not ready"})
	case err != nil:
		s.logger.Error("list video sources", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not list video sources"})
	default:
		c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: sources})
	}
}

func (s *Server) videoSourcesLive(c *gin.Context) {
	streamSnapshots(c, s.logger, "sources", s.db.ListVideoSources)
}
