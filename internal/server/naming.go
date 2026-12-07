package server

import (
	"net/http"
	"time"

	"biligo/internal/naming"
	"github.com/gin-gonic/gin"
)

type filenamePreviewItem struct {
	Key         string                `json:"key"`
	Title       string                `json:"title"`
	Description string                `json:"description"`
	Active      bool                  `json:"active"`
	Files       []filenamePreviewFile `json:"files"`
}

type filenamePreviewFile struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

func (s *Server) previewFilenameTemplates(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var draft naming.Settings
	if err := c.ShouldBindJSON(&draft); err != nil || draft == nil {
		biliError(c, http.StatusBadRequest, "无效的命名预览请求")
		return
	}
	for key, raw := range draft {
		if !naming.IsSetting(key) {
			biliError(c, http.StatusBadRequest, "预览请求包含未知命名选项")
			return
		}
		if err := naming.Validate(key, raw); err != nil {
			biliError(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	config, err := s.db.NamingSettings(c.Request.Context())
	if err != nil {
		settingError(c, err)
		return
	}
	config = config.Overlay(draft)
	when := time.Date(2026, 5, 13, 12, 34, 56, 0, time.FixedZone("UTC+8", 8*60*60))
	examples := []struct {
		key, title, detail, root string
		media                    naming.Media
	}{
		{"single_page", "单 P 视频", "单个分 P 的文件路径", "视频源路径",
			naming.Media{VideoID: 1, PID: 1, Title: "示例单P视频标题", PageTitle: "示例单P视频标题", BVID: "BV1sp411c7mD"}},
		{"multi_page", "多 P 视频", "多分 P 视频的文件路径", "视频源路径",
			naming.Media{VideoID: 2, PID: 1, MultiPage: true, Title: "示例多P视频标题", PageTitle: "P1 开场", BVID: "BV1mp411c7mD"}},
		{"collection_unified", "合集统一模式", "合集内分 P 的文件路径", "合集源路径",
			naming.Media{VideoID: 3, PID: 1, Collection: true, MultiPage: true, Season: 1, Episode: 3, Title: "合集示例视频标题", PageTitle: "合集分P标题", BVID: "BV1cl411c7mD"}},
		{"bangumi", "番剧", "番剧分集的文件路径", "番剧源路径",
			naming.Media{VideoID: 4, SourceID: 1, PID: 1, Bangumi: true, Season: 2, Episode: 1, EpisodeID: "123", Series: "示例番剧", Title: "示例番剧 第1集", PageTitle: "第1集", BVID: "BV1bg411c7mD"}},
	}
	items := make([]filenamePreviewItem, 0, len(examples))
	for _, example := range examples {
		media := example.media
		media.Published, media.Favorited, media.Author = when, when.AddDate(0, 0, 1), "示例UP主"
		path, err := config.Resolve(example.root, media, ".mp4")
		if err != nil {
			biliError(c, http.StatusBadRequest, err.Error())
			return
		}
		items = append(items, filenamePreviewItem{Key: example.key, Title: example.title, Description: example.detail,
			Active: !media.Collection || config.CollectionUnified(), Files: []filenamePreviewFile{{Label: "视频文件", Path: path}}})
	}
	biliOK(c, gin.H{"items": items, "warnings": []string{}})
}
