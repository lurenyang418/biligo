package server

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"biligo/internal/bilibili"
	"github.com/gin-gonic/gin"
)

func (s *Server) proxyVideoStream(c *gin.Context) {
	address := c.Query("url")
	parsed, err := url.Parse(address)
	if err != nil || parsed == nil || parsed.Host == "" || !bilibili.MediaURLAllowed(address) {
		biliError(c, http.StatusBadRequest, "无效的视频流地址")
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		biliError(c, http.StatusBadRequest, "无效的视频流地址")
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Accept-Encoding", "identity")
	if value := c.GetHeader("Range"); value != "" {
		req.Header.Set("Range", value)
	}
	client := &http.Client{Transport: s.network, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || !bilibili.MediaURLAllowed(req.URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		biliError(c, http.StatusBadGateway, "视频流请求失败")
		return
	}
	defer resp.Body.Close()
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(name); v != "" {
			c.Header(name, v)
		}
	}
	c.Header("Cache-Control", "private, no-cache")
	c.Header("Access-Control-Expose-Headers", "Content-Type, Content-Length, Content-Range, Accept-Ranges")
	c.Status(resp.StatusCode)
	if c.Request.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(c.Writer, resp.Body); err != nil && !strings.Contains(err.Error(), "closed network connection") {
		s.logger.Debug("video proxy stream ended", "error", err)
	}
}
