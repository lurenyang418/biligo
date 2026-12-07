package server

import (
	"errors"
	"net/http"
	"strings"

	"biligo/internal/bilibili"
	"github.com/gin-gonic/gin"
)

func (s *Server) searchBilibili(c *gin.Context) {
	var query struct {
		Keyword string `form:"keyword"`
		Kind    string `form:"search_type"`
		Page    int    `form:"page"`
		Size    int    `form:"page_size"`
	}
	query.Page, query.Size = 1, 20
	if c.ShouldBindQuery(&query) != nil || query.Page <= 0 || query.Size <= 0 || query.Size > 50 {
		biliError(c, http.StatusBadRequest, "无效的搜索分页参数")
		return
	}
	query.Keyword = strings.TrimSpace(query.Keyword)
	if query.Keyword == "" {
		biliError(c, http.StatusBadRequest, "搜索关键词不能为空")
		return
	}
	switch query.Kind {
	case "video", "bili_user", "media_bangumi", "media_ft":
	default:
		biliError(c, http.StatusBadRequest, "不支持的搜索类型")
		return
	}
	ctx := c.Request.Context()
	size := query.Size
	if query.Kind == "media_bangumi" {
		size = (size + 1) / 2
	}
	result, err := s.bili.Search(ctx, query.Keyword, query.Kind, query.Page, size)
	if query.Kind == "media_bangumi" && query.Size > 1 && ctx.Err() == nil && !errors.Is(err, bilibili.ErrRestricted) {
		films, filmErr := s.bili.Search(ctx, query.Keyword, "media_ft", query.Page, query.Size-size)
		switch {
		case err != nil && filmErr == nil:
			result, err = films, nil
		case err == nil && filmErr == nil:
			result.Items = append(result.Items, films.Items...)
			result.Total += films.Total
			result.Pages = max(result.Pages, films.Pages)
		case errors.Is(filmErr, bilibili.ErrRestricted):
			err = filmErr
		}
	}
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "results": result.Items, "total": result.Total, "num_pages": result.Pages,
		"page": query.Page, "page_size": query.Size})
}
