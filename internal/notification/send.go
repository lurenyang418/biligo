package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const defaultSynologyTemplate = ":loudspeaker: ------{{title}}------ :loudspeaker:\n{{content}}"

var placeholder = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

type Message struct {
	Title   string
	Content string
	Event   string
}

type Sender struct {
	Transport http.RoundTripper
}

func (s Sender) Send(ctx context.Context, c Config, message Message) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if !c.Configured() {
		return errors.New("请先配置推送渠道")
	}
	var request *http.Request
	var err error
	if c.ActiveChannel == "telegram" {
		body, _ := json.Marshal(map[string]any{
			"chat_id": c.TelegramChatID, "text": message.Title + "\n\n" + message.Content,
			"disable_web_page_preview": true,
		})
		address := strings.TrimRight(c.TelegramAPIBase, "/") + "/bot" + c.TelegramToken + "/sendMessage"
		request, err = http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
		if err != nil {
			return errors.New("Telegram 请求格式无效")
		}
		request.Header.Set("Content-Type", "application/json")
	} else {
		request, err = c.webhookRequest(ctx, message)
		if err != nil {
			return err
		}
	}

	client := http.Client{
		Transport: s.Transport,
		Timeout:   time.Duration(c.TimeoutSeconds) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(request)
	if err != nil {
		return errors.New("无法连接推送服务")
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return errors.New("推送服务返回重定向")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	ok := res.StatusCode >= 200 && res.StatusCode < 300
	if c.ActiveChannel == "telegram" {
		var result struct {
			OK bool `json:"ok"`
		}
		ok = ok && err == nil && json.Unmarshal(body, &result) == nil && result.OK
	} else {
		ok = ok || err == nil && webhookAcknowledged(body)
	}
	if !ok {
		return fmt.Errorf("推送服务拒绝请求（HTTP %d）", res.StatusCode)
	}
	return nil
}

func (c Config) webhookRequest(ctx context.Context, message Message) (*http.Request, error) {
	fields := map[string]string{
		"source": "biligo", "title": message.Title, "content": message.Content, "channel": "webhook",
		"event": message.Event, "sent_at": time.Now().UTC().Format(time.RFC3339),
	}
	format := c.WebhookFormat
	if format == "auto" {
		format = "generic"
		if strings.Contains(strings.ToLower(c.WebhookURL), "/api/v1/message/opensend") {
			format = "opensend"
		}
	}
	contentType := "application/json"
	var body []byte
	switch format {
	case "opensend":
		body, _ = json.Marshal(map[string]any{"title": message.Title, "content": message.Content, "imageUrl": nil, "proxy": false})
	case "custom":
		if c.WebhookBody == "" {
			return nil, errors.New("未配置 Webhook 自定义 POST Body")
		}
		body = renderWebhookTemplate(c.WebhookBody, fields)
	case "synology_chat":
		template := c.SynologyTemplate
		if strings.TrimSpace(template) == "" {
			template = defaultSynologyTemplate
		}
		fields["content"] = plainChatText(fields["content"])
		text := replaceFields(template, fields, false)
		payload, _ := json.Marshal(map[string]string{"text": text, "username": "biligo"})
		body = []byte(url.Values{"payload": {string(payload)}}.Encode())
		contentType = "application/x-www-form-urlencoded"
	default:
		body, _ = json.Marshal(fields)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Webhook 请求格式无效")
	}
	request.Header.Set("Content-Type", contentType)
	if c.WebhookBearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+c.WebhookBearerToken)
		if format == "opensend" {
			request.Header.Set("apikey", c.WebhookBearerToken)
		}
	}
	custom, err := customHeaders(c.WebhookHeaders)
	if err != nil {
		return nil, err
	}
	for name, values := range custom {
		request.Header[name] = values
	}
	if format == "synology_chat" {
		request.Header.Set("Content-Type", contentType)
	}
	return request, nil
}

func replaceFields(template string, fields map[string]string, raw bool) string {
	return placeholder.ReplaceAllStringFunc(template, func(token string) string {
		key := token[2 : len(token)-2]
		if value, ok := fields[key]; ok {
			return value
		}
		if raw {
			if key, ok := strings.CutSuffix(key, "_json"); ok {
				if value, ok := fields[key]; ok {
					encoded, _ := json.Marshal(value)
					return string(encoded)
				}
			}
			if key, ok := strings.CutSuffix(key, "_urlencoded"); ok {
				if value, ok := fields[key]; ok {
					return strings.NewReplacer("%2A", "*", "~", "%7E").Replace(url.QueryEscape(value))
				}
			}
		}
		return token
	})
}

func renderWebhookTemplate(template string, fields map[string]string) []byte {
	decoder := json.NewDecoder(strings.NewReader(template))
	decoder.UseNumber()
	var value any
	if json.Valid([]byte(template)) && decoder.Decode(&value) == nil {
		encoded, _ := json.Marshal(renderJSONFields(value, fields))
		return encoded
	}
	return []byte(replaceFields(template, fields, true))
}

func renderJSONFields(value any, fields map[string]string) any {
	switch v := value.(type) {
	case string:
		token := strings.TrimSpace(v)
		if afterOpen, ok := strings.CutPrefix(token, "{{"); ok {
			if key, ok := strings.CutSuffix(afterOpen, "}}"); ok {
				if value, ok := fields[strings.TrimSpace(key)]; ok {
					return value
				}
			}
		}
		return replaceFields(v, fields, false)
	case map[string]any:
		for key, item := range v {
			v[key] = renderJSONFields(item, fields)
		}
	case []any:
		for i, item := range v {
			v[i] = renderJSONFields(item, fields)
		}
	}
	return value
}

func plainChatText(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if item, ok := strings.CutPrefix(trimmed, "- "); ok {
			line = "• " + item
		} else if heading := strings.TrimLeft(trimmed, "#"); strings.HasPrefix(heading, " ") {
			line = strings.TrimSpace(heading)
		}
		lines[i] = strings.NewReplacer("**", "", "`", "").Replace(line)
	}
	return strings.Join(lines, "\n")
}

func webhookAcknowledged(body []byte) bool {
	isSuccessText := func(text string) bool {
		return slices.Contains([]string{"0", "200", "ok", "success"}, strings.ToLower(strings.TrimSpace(text)))
	}
	if isSuccessText(string(body)) {
		return true
	}
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return false
	}
	if value["success"] == true || value["ok"] == true {
		return true
	}
	for _, field := range []string{"code", "errcode", "status", "status_code", "errno"} {
		if fieldValue, ok := value[field]; ok && isSuccessText(fmt.Sprint(fieldValue)) {
			return true
		}
	}
	for _, field := range []string{"message", "msg", "errmsg"} {
		text, _ := value[field].(string)
		text = strings.ToLower(text)
		if strings.Contains(text, "success") || strings.Contains(text, "ok") || strings.Contains(text, "成功") {
			return true
		}
	}
	return false
}
