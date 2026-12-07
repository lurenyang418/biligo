package notification

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type requestFixture func(*http.Request) (*http.Response, error)

func (f requestFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNotificationWireFormats(t *testing.T) {
	type capture struct {
		path        string
		contentType string
		apiKey      string
		body        []byte
	}
	requests := make(chan capture, 1)
	sender := Sender{Transport: requestFixture(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		requests <- capture{r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("apikey"), body}
		response := &http.Response{StatusCode: http.StatusNoContent}
		if strings.HasPrefix(r.URL.Path, "/bot") {
			response.StatusCode = http.StatusOK
			response.Body = io.NopCloser(strings.NewReader(`{"ok":true}`))
		}
		return response, nil
	})}

	config := Defaults()
	config.ActiveChannel = "webhook"
	config.WebhookURL = "https://fixture.test/api/v1/message/opensend"
	config.WebhookBearerToken = "secret"
	message := Message{Title: "标题", Content: "文本 & \"引号\"", Event: "test_notification"}
	send := func() capture {
		t.Helper()
		if err := sender.Send(t.Context(), config, message); err != nil {
			t.Fatal(err)
		}
		return <-requests
	}
	got := send()
	var payload map[string]any
	if err := json.Unmarshal(got.body, &payload); err != nil || len(payload) != 4 || payload["title"] != message.Title ||
		payload["content"] != message.Content || got.apiKey != "secret" {
		t.Fatalf("invalid OpenSend request: %+v %v", got, payload)
	}

	config.WebhookFormat = "custom"
	config.WebhookBody = `{"message":"{{content}}","info":["{{ event }}"]}`
	got = send()
	var custom struct {
		Message string
		Info    []string
	}
	if err := json.Unmarshal(got.body, &custom); err != nil || custom.Message != message.Content ||
		len(custom.Info) != 1 || custom.Info[0] != message.Event {
		t.Fatalf("invalid custom JSON body: %s", got.body)
	}
	config.WebhookBody = "message={{content_urlencoded}}"
	config.WebhookHeaders = `{"Content-Type":"application/x-www-form-urlencoded"}`
	got = send()
	form, err := url.ParseQuery(string(got.body))
	if err != nil || form.Get("message") != message.Content || got.contentType != "application/x-www-form-urlencoded" {
		t.Fatalf("invalid custom form: %+v", got)
	}

	config.WebhookFormat = "synology_chat"
	config.SynologyTemplate = "{{title}}: {{content}}"
	config.WebhookHeaders = `{"Content-Type":"application/json"}`
	got = send()
	form, err = url.ParseQuery(string(got.body))
	var chat map[string]string
	if err != nil || json.Unmarshal([]byte(form.Get("payload")), &chat) != nil || chat["text"] != message.Title+": "+message.Content ||
		got.contentType != "application/x-www-form-urlencoded" {
		t.Fatalf("invalid Synology form: %+v", got)
	}

	config.ActiveChannel = "telegram"
	config.TelegramAPIBase = "https://fixture.test"
	config.TelegramChatID = "-1234"
	config.TelegramToken = "123:fixture"
	got = send()
	payload = nil
	if err := json.Unmarshal(got.body, &payload); err != nil || payload["chat_id"] != "-1234" ||
		payload["text"] != message.Title+"\n\n"+message.Content ||
		payload["disable_web_page_preview"] != true || got.path != "/bot123:fixture/sendMessage" {
		t.Fatalf("invalid Telegram request: %+v %v", got, payload)
	}
}

func TestNotificationDeliveryDoesNotFollowRedirect(t *testing.T) {
	sender := Sender{Transport: requestFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "fixture.test" {
			t.Fatalf("notification followed redirect to %s", r.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect,
			Header:     http.Header{"Location": {"https://other.test/fixture-sensitive"}},
		}, nil
	})}
	config := Defaults()
	config.ActiveChannel = "webhook"
	config.WebhookURL = "https://fixture.test"
	config.WebhookBearerToken = "fixture-sensitive"
	if err := sender.Send(t.Context(), config, Message{Title: "test"}); err == nil || strings.Contains(err.Error(), "fixture-sensitive") {
		t.Fatalf("unexpected redirect result: %v", err)
	}
}
