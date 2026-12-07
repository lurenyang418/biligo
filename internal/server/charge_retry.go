package server

import (
	"errors"
	"fmt"
	"net/http"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) retryChargeVideos(c *gin.Context) {
	kind, id, ok := scanSourceID(c)
	if !ok {
		return
	}
	result, err := s.db.RetryChargeVideos(c.Request.Context(), kind, id)
	switch {
	case errors.Is(err, database.ErrChargeRetryUnsupported):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, database.ErrChargeRetryDisabled):
		biliError(c, http.StatusConflict, err.Error())
	case err != nil:
		sourceControlError(c, err)
	default:
		message := "该视频源没有可重试的充电视频"
		if result.Resetted {
			message = fmt.Sprintf("已为 %d 个充电视频的 %d 个分 P 提交下载重试", result.ResettedVideos, result.ResettedPages)
		}
		biliOK(c, struct {
			database.VideoBatchReset
			Success    bool                    `json:"success"`
			SourceID   int32                   `json:"source_id"`
			SourceType database.ScanSourceKind `json:"source_type"`
			Message    string                  `json:"message"`
		}{VideoBatchReset: result, Success: true, SourceID: id, SourceType: kind, Message: message})
	}
}
