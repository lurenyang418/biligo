package server

import (
	"errors"
	"fmt"
	"net/http"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) clearAIHistory(c *gin.Context) {
	ctx := c.Request.Context()
	var removed int64
	var err error
	if len(c.Params) == 0 {
		var result database.MaintenanceResult
		result, err = s.db.Maintain(ctx, "clear_ai_history")
		if result.RemovedRows != nil {
			removed = *result.RemovedRows
		}
	} else {
		kind, id, ok := scanSourceID(c)
		if !ok {
			return
		}
		removed, err = s.db.ClearSourceAIHistory(ctx, kind, id)
	}
	if errors.Is(err, database.ErrCatalogReadOnly) {
		biliError(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		biliOK(c, gin.H{"success": false, "message": "无法清除 AI 对话历史"})
		return
	}
	biliOK(c, gin.H{"success": true, "message": fmt.Sprintf("已清除 %d 条 AI 对话记录", removed)})
}
