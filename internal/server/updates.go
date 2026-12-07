package server

import "github.com/gin-gonic/gin"

func (s *Server) imageUpdateStatus(c *gin.Context) {
	biliOK(c, s.updates.Status(c.Request.Context()))
}
