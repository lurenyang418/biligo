package server

import (
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) deleteVideo(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的视频 ID")
		return
	}
	taskID, err := s.db.QueueVideoDeletion(c.Request.Context(), int32(id))
	if errors.Is(err, database.ErrVideoAlreadyDeleted) {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.videoResetResponse(c, nil, err)
		return
	}
	biliOK(c, gin.H{"success": true, "video_id": id, "task_id": taskID, "message": "视频删除任务已加入队列"})
}
