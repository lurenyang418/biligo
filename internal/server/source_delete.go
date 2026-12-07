package server

import (
	"net/http"
	"strconv"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) deleteSource(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	deleteFiles := false
	if raw, present := c.GetQuery("delete_local_files"); present {
		flag, err := strconv.ParseBool(raw)
		if err != nil {
			biliError(c, http.StatusBadRequest, "无效的本地文件删除选项")
			return
		}
		deleteFiles = flag
	}
	taskID, err := s.db.QueueSourceDeletion(c.Request.Context(), database.DeleteSourcePayload{Kind: kind, ID: id, DeleteFiles: deleteFiles})
	if err != nil {
		sourceControlError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "source_id": id, "source_type": kind, "task_id": taskID, "message": "视频源删除任务已加入队列"})
}
