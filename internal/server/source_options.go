package server

import (
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

func (s *Server) updateSourceOptions(c *gin.Context) {
	if len(c.Params) != 2 {
		biliError(c, http.StatusBadRequest, "缺少来源类型或 ID")
		return
	}
	kind := c.Params[0].Value
	id, err := strconv.ParseInt(c.Params[1].Value, 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的来源 ID")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var patch *database.SourceOptionsPatch
	if err := c.ShouldBindJSON(&patch); err != nil || patch == nil {
		biliError(c, http.StatusBadRequest, "下载选项格式不正确")
		return
	}
	source, err := s.db.PatchSourceOptions(c.Request.Context(), kind, int32(id), *patch)
	switch {
	case errors.Is(err, database.ErrSourceTypeUnsupported):
		biliError(c, http.StatusNotImplemented, err.Error())
	case errors.Is(err, database.ErrInvalidSourceFilter):
		biliError(c, http.StatusBadRequest, err.Error())
	case err != nil:
		sourceControlError(c, err)
	default:
		type response struct {
			database.VideoSource
			FilterOption  *database.StreamFilter `json:"filter_option"`
			UseDynamicAPI bool                   `json:"use_dynamic_api"`
			SourceType    string                 `json:"source_type"`
			SourceID      int32                  `json:"source_id"`
			Success       bool                   `json:"success"`
			Message       string                 `json:"message"`
		}
		biliOK(c, response{VideoSource: source, FilterOption: source.FilterOption, UseDynamicAPI: source.UseDynamicAPI != nil && *source.UseDynamicAPI,
			SourceType: kind, SourceID: int32(id), Success: true, Message: "下载选项已更新"})
	}
}
