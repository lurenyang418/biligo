package notification

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/http/httpguts"
)

const telegramBase = "https://api.telegram.org"

var telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

type Config struct {
	ActiveChannel      string `json:"active_channel"`
	TelegramToken      string `json:"telegram_bot_token"`
	TelegramChatID     string `json:"telegram_chat_id"`
	TelegramAPIBase    string `json:"telegram_api_base"`
	WebhookURL         string `json:"webhook_url"`
	WebhookBearerToken string `json:"webhook_bearer_token"`
	WebhookHeaders     string `json:"webhook_custom_headers"`
	WebhookFormat      string `json:"webhook_format"`
	WebhookBody        string `json:"webhook_custom_body"`
	SynologyTemplate   string `json:"webhook_synology_chat_template"`
	ScanEnabled        bool   `json:"enable_scan_notifications"`
	MinVideos          int    `json:"notification_min_videos"`
	TimeoutSeconds     int    `json:"notification_timeout"`
	RetryCount         int    `json:"notification_retry_count"`
}

func Defaults() Config {
	return Config{
		ActiveChannel: "none", TelegramAPIBase: telegramBase, WebhookFormat: "auto",
		MinVideos: 1, TimeoutSeconds: 15, RetryCount: 3,
	}
}

func (c *Config) Normalize() {
	for _, field := range []*string{
		&c.ActiveChannel, &c.TelegramToken, &c.TelegramChatID, &c.TelegramAPIBase,
		&c.WebhookURL, &c.WebhookBearerToken, &c.WebhookHeaders, &c.WebhookFormat, &c.WebhookBody,
	} {
		*field = strings.TrimSpace(*field)
	}
	c.WebhookFormat = strings.ToLower(c.WebhookFormat)
	if c.TelegramAPIBase == "" {
		c.TelegramAPIBase = telegramBase
	}
	if c.WebhookFormat == "" {
		c.WebhookFormat = "auto"
	}
}

func (c Config) Configured() bool {
	switch c.ActiveChannel {
	case "telegram":
		return c.TelegramToken != "" && c.TelegramChatID != ""
	case "webhook":
		return c.WebhookURL != ""
	}
	return false
}

func (c Config) Validate() error {
	switch c.ActiveChannel {
	case "none", "telegram", "webhook":
	default:
		return errors.New("无效的推送渠道")
	}
	switch c.WebhookFormat {
	case "auto", "generic", "opensend", "custom", "synology_chat":
	default:
		return errors.New("无效的 Webhook 格式")
	}
	if c.MinVideos < 1 || c.MinVideos > 100 || c.TimeoutSeconds < 5 || c.TimeoutSeconds > 60 ||
		c.RetryCount < 1 || c.RetryCount > 5 {
		return errors.New("通知阈值、超时时间或重试次数超出范围")
	}
	if base := endpoint(c.TelegramAPIBase); base == nil || base.RawQuery != "" || base.ForceQuery {
		return errors.New("Telegram API 地址无效")
	}
	if c.TelegramToken != "" && !telegramToken.MatchString(c.TelegramToken) {
		return errors.New("Telegram Bot Token 格式无效")
	}
	if c.WebhookURL != "" && endpoint(c.WebhookURL) == nil {
		return errors.New("Webhook 地址无效")
	}
	if !httpguts.ValidHeaderFieldValue(c.WebhookBearerToken) {
		return errors.New("Webhook Token 格式无效")
	}
	_, err := customHeaders(c.WebhookHeaders)
	return err
}

func endpoint(raw string) *url.URL {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil
	}
	return parsed
}

func customHeaders(raw string) (http.Header, error) {
	headers := make(http.Header)
	if raw == "" {
		return headers, nil
	}
	var fields map[string]*string
	if json.Unmarshal([]byte(raw), &fields) != nil || fields == nil {
		return nil, errors.New("Webhook 自定义 Headers 必须是 JSON 对象")
	}
	for name, value := range fields {
		name = strings.TrimSpace(name)
		if value == nil || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(*value) {
			return nil, errors.New("Webhook 自定义 Header 格式无效")
		}
		switch strings.ToLower(name) {
		case "host", "connection", "content-length", "transfer-encoding", "trailer", "upgrade", "proxy-authorization":
			return nil, errors.New("Webhook 自定义 Headers 包含保留字段")
		}
		if _, exists := headers[http.CanonicalHeaderKey(name)]; exists {
			return nil, errors.New("Webhook 自定义 Headers 包含重复字段")
		}
		headers.Set(name, strings.TrimSpace(*value))
	}
	return headers, nil
}

// ReadConfig fills defaults omitted by older databases.
func ReadConfig(raw []byte) (Config, error) {
	config := Defaults()
	if len(raw) == 0 || string(raw) == "null" {
		return config, nil
	}
	var channel struct {
		ActiveChannel *string `json:"active_channel"`
	}
	if json.Unmarshal(raw, &config) != nil || json.Unmarshal(raw, &channel) != nil {
		return Config{}, errors.New("已保存的推送配置格式无效")
	}
	config.Normalize()
	if channel.ActiveChannel == nil {
		switch {
		case config.TelegramToken != "" && config.TelegramChatID != "":
			config.ActiveChannel = "telegram"
		case config.WebhookURL != "":
			config.ActiveChannel = "webhook"
		}
	}
	return config, nil
}

func ApplyPatch(config Config, patch []byte) (Config, error) {
	if json.Unmarshal(patch, &config) != nil {
		return Config{}, errors.New("推送配置格式无效")
	}
	config.Normalize()
	return config, config.Validate()
}
