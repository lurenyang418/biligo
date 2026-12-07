package server

import (
	"net/http"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) updateSourceDeletedMode(once bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		kind, id, ok := scanSourceID(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
		var request struct {
			Persistent *bool `json:"scan_deleted_videos"`
			Once       *bool `json:"scan_deleted_videos_once"`
		}
		if err := c.ShouldBindJSON(&request); err != nil ||
			(once && (request.Once == nil || request.Persistent != nil)) ||
			(!once && (request.Persistent == nil || request.Once != nil)) {
			biliError(c, http.StatusBadRequest, "缺少对应的扫描已删除视频状态")
			return
		}
		enabled := request.Persistent
		if once {
			enabled = request.Once
		}
		modes, err := s.db.SetSourceDeletedMode(c.Request.Context(), kind, id, once, *enabled)
		if err != nil {
			sourceControlError(c, err)
			return
		}
		biliOK(c, struct {
			database.SourceDeletedModes
			Success    bool                    `json:"success"`
			SourceID   int32                   `json:"source_id"`
			SourceType database.ScanSourceKind `json:"source_type"`
			Message    string                  `json:"message"`
		}{
			SourceDeletedModes: modes,
			Success:            true, SourceID: id, SourceType: kind, Message: "扫描已删除视频设置已更新",
		})
	}
}
