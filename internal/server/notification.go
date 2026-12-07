package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"biligo/internal/database"
	"biligo/internal/notification"
	"github.com/gin-gonic/gin"
)

func notificationBody(c *gin.Context) []byte {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	var object map[string]json.RawMessage
	if err != nil || json.Unmarshal(body, &object) != nil || object == nil {
		biliError(c, http.StatusBadRequest, "推送配置必须是 JSON 对象")
		return nil
	}
	return body
}

func (s *Server) getNotificationConfig(c *gin.Context) {
	config, err := s.db.NotificationConfig(c.Request.Context())
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, config)
}

func (s *Server) updateNotificationConfig(c *gin.Context) {
	body := notificationBody(c)
	if body == nil {
		return
	}
	if err := s.db.PatchNotificationConfig(c.Request.Context(), body); err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, "推送配置更新成功")
}

func (s *Server) notificationStatus(c *gin.Context) {
	config, err := s.db.NotificationConfig(c.Request.Context())
	if err != nil {
		settingError(c, err)
		return
	}
	stats, err := s.db.ScanNotificationStats(c.Request.Context())
	if err != nil {
		settingError(c, err)
		return
	}
	biliOK(c, struct {
		Configured bool `json:"configured"`
		Enabled    bool `json:"enabled"`
		database.ScanNotificationStats
	}{config.Configured(), config.ScanEnabled, stats})
}

func (s *Server) testNotification(c *gin.Context) {
	body := notificationBody(c)
	if body == nil {
		return
	}
	var request struct {
		Message *string `json:"custom_message"`
	}
	if json.Unmarshal(body, &request) != nil {
		biliError(c, http.StatusBadRequest, "测试推送消息格式无效")
		return
	}
	ctx := c.Request.Context()
	config, err := s.db.NotificationConfig(ctx)
	if err != nil {
		settingError(c, err)
		return
	}
	config, err = notification.ApplyPatch(config, body)
	if err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	message := notification.Message{
		Title: "测试推送", Content: "这是一条 biligo 测试推送消息。", Event: "test_notification",
	}
	if request.Message != nil {
		message.Title = "自定义测试推送"
		message.Content = strings.TrimSpace(*request.Message)
		message.Event = "custom_test_notification"
	}
	if err := s.notifications.Send(ctx, config, message); err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: gin.H{"success": false, "message": err.Error()}})
		return
	}
	biliOK(c, gin.H{"success": true, "message": "测试推送发送成功"})
}
