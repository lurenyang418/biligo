package server

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"biligo/internal/bilibili"
	"github.com/gin-gonic/gin"
)

func (s *Server) biliSubmissionVideos(c *gin.Context) {
	uid, err := strconv.ParseInt(c.Param("param"), 10, 64)
	if err != nil || uid <= 0 {
		biliError(c, http.StatusBadRequest, "无效的 UP 主 ID")
		return
	}
	var params struct {
		Page     int    `form:"page"`
		PageSize int    `form:"page_size"`
		Keyword  string `form:"keyword"`
	}
	params.Page, params.PageSize = 1, 50
	if err := c.ShouldBindQuery(&params); err != nil || params.Page <= 0 || params.PageSize <= 0 || params.PageSize > 50 {
		biliError(c, http.StatusBadRequest, "无效的投稿分页参数")
		return
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	videos, total, err := s.bili.SubmissionVideos(c.Request.Context(), cred, uid, params.Page, params.PageSize, params.Keyword)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"videos": videos, "total": total, "page": params.Page, "page_size": params.PageSize})
}

func (s *Server) updateSubmissionSelection(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的投稿来源 ID")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var request struct {
		Selected []string `json:"selected_videos"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Selected == nil {
		biliError(c, http.StatusBadRequest, "缺少历史投稿选择列表")
		return
	}
	selected, err := normalizeSubmissionSelection(request.Selected)
	if err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.SetSubmissionSelection(c.Request.Context(), int32(id), selected); err != nil {
		sourceControlError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "source_id": id, "selected_count": len(selected), "message": "历史投稿选择已更新"})
}

func normalizeSubmissionSelection(selected []string) ([]string, error) {
	for i, bvid := range selected {
		bvid = strings.TrimSpace(bvid)
		if !bilibili.ValidBVID(bvid) {
			return nil, errors.New("历史投稿选择包含无效的 BV 号")
		}
		selected[i] = bvid
	}
	slices.Sort(selected)
	return slices.Compact(selected), nil
}
