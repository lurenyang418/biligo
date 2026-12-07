package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"biligo/internal/network"
	"github.com/gin-gonic/gin"
)

type proxyTestResult struct {
	Success   bool    `json:"success"`
	LatencyMS int64   `json:"latency_ms"`
	Status    *int    `json:"status"`
	Error     *string `json:"error"`
}

func (s *Server) testProxy(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10))
	var request *struct {
		Proxy string `json:"proxy"`
	}
	if err != nil || json.Unmarshal(body, &request) != nil || request == nil {
		biliError(c, http.StatusBadRequest, "代理测试请求必须是 JSON 对象")
		return
	}
	ctx := c.Request.Context()
	address := strings.TrimSpace(request.Proxy)
	if address == "" {
		address, err = s.db.NetworkProxy(ctx)
		if err != nil {
			settingError(c, err)
			return
		}
	}
	if _, err := network.ParseProxy(address); err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	biliOK(c, s.proxyProbe(ctx, address))
}

func probeProxy(ctx context.Context, address string) proxyTestResult {
	transport := network.NewProxyTransport(func(context.Context) (string, error) { return address, nil })
	client := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.google.com/", nil)
	if err != nil {
		message := "无法创建代理测试请求"
		return proxyTestResult{Error: &message}
	}
	started := time.Now()
	res, err := client.Do(req)
	result := proxyTestResult{LatencyMS: time.Since(started).Milliseconds()}
	if err != nil {
		message := "连接测试目标失败，请检查代理地址和网络"
		result.Error = &message
		return result
	}
	_ = res.Body.Close()
	result.Status = &res.StatusCode
	result.Success = res.StatusCode >= 200 && res.StatusCode < 400
	if !result.Success {
		message := fmt.Sprintf("谷歌官网返回 HTTP %d", res.StatusCode)
		result.Error = &message
	}
	return result
}
