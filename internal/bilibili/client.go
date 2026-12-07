// Package bilibili reads the upstream Bilibili API using the configured account.
package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrCredential = errors.New("未设置有效的 B 站凭证")
	ErrInvalidID  = errors.New("无效的 B 站标识")
	ErrRestricted = errors.New("B 站暂时限制此请求，请稍后重试")
	ErrUpstream   = errors.New("B 站接口暂不可用")
)

const (
	apiOrigin   = "https://api.bilibili.com"
	webOrigin   = "https://www.bilibili.com"
	maxResponse = 8 << 20
)

type Credential struct {
	Sessdata           string  `json:"sessdata"`
	BiliJCT            string  `json:"bili_jct"`
	Buvid3             string  `json:"buvid3"`
	DedeUserID         string  `json:"dedeuserid"`
	ACTimeValue        string  `json:"ac_time_value"`
	Buvid4             *string `json:"buvid4"`
	DedeUserIDChecksum *string `json:"dedeuserid_ckmd5"`
}

func (c Credential) Complete() bool {
	return c.Sessdata != "" && c.BiliJCT != "" && c.Buvid3 != "" && c.DedeUserID != ""
}

func (c *Credential) Normalize() error {
	for _, v := range []*string{&c.Sessdata, &c.BiliJCT, &c.Buvid3, &c.DedeUserID, &c.ACTimeValue, c.Buvid4, c.DedeUserIDChecksum} {
		if v == nil {
			continue
		}
		*v = strings.TrimSpace(*v)
		if len(*v) > 4096 || (&http.Cookie{Name: "field", Value: *v}).Valid() != nil {
			return errors.New("B 站凭证格式不正确")
		}
	}
	if !c.Complete() {
		return ErrCredential
	}
	id, err := strconv.ParseInt(c.DedeUserID, 10, 64)
	if err != nil || id <= 0 {
		return errors.New("B 站用户 ID 格式不正确")
	}
	return nil
}

func (c Credential) setCookies(req *http.Request) error {
	fields := map[string]string{"SESSDATA": c.Sessdata, "bili_jct": c.BiliJCT, "buvid3": c.Buvid3, "DedeUserID": c.DedeUserID, "ac_time_value": c.ACTimeValue}
	if c.Buvid4 != nil {
		fields["buvid4"] = *c.Buvid4
	}
	if c.DedeUserIDChecksum != nil {
		fields["DedeUserID__ckMd5"] = *c.DedeUserIDChecksum
	}
	for name, value := range fields {
		if value == "" {
			continue
		}
		cookie := &http.Cookie{Name: name, Value: value}
		if cookie.Valid() != nil {
			return ErrCredential
		}
		req.AddCookie(cookie)
	}
	return nil
}

type APIError struct{ Code int }

func (e *APIError) Error() string { return fmt.Sprintf("B 站返回错误码 %d", e.Code) }

type Client struct {
	http          *http.Client
	ready         chan struct{}
	bangumiTitles bangumiTitleCache
}

func New(transport http.RoundTripper) *Client {
	return &Client{
		http: &http.Client{Transport: transport, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		ready: make(chan struct{}, 4),
	}
}

func (c *Client) get(ctx context.Context, path string, query url.Values, cred Credential, payload any) error {
	return c.getField(ctx, path, query, cred, "data", payload)
}

func (c *Client) getField(ctx context.Context, path string, query url.Values, cred Credential, field string, payload any) error {
	u := apiOrigin + path
	if len(query) != 0 {
		u += "?" + query.Encode()
	}
	for attempt := 0; attempt < 2; attempt++ {
		retry, err := c.getFieldOnce(ctx, u, cred, field, payload, nil)
		if !retry || attempt == 1 {
			return err
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ErrUpstream
}

func (c *Client) getOnce(ctx context.Context, address string, cred Credential, payload any, cookies *[]*http.Cookie) (bool, error) {
	return c.getFieldOnce(ctx, address, cred, "data", payload, cookies)
}

func (c *Client) getFieldOnce(ctx context.Context, address string, cred Credential, field string, payload any, cookies *[]*http.Cookie) (bool, error) {
	select {
	case c.ready <- struct{}{}:
		defer func() { <-c.ready }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, ErrUpstream
	}
	setWebHeaders(req)
	if err := cred.setCookies(req); err != nil {
		return false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, ErrUpstream
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests, http.StatusForbidden, http.StatusPreconditionFailed:
		return false, ErrRestricted
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true, ErrUpstream
	default:
		return false, fmt.Errorf("%w (HTTP %d)", ErrUpstream, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil || len(body) > maxResponse {
		return false, ErrUpstream
	}
	var envelope struct {
		Code   *int            `json:"code"`
		Data   json.RawMessage `json:"data"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Code == nil {
		return false, ErrUpstream
	}
	switch *envelope.Code {
	case 0:
	case -101:
		return false, ErrCredential
	case -352, -412, -509:
		return false, ErrRestricted
	default:
		return false, &APIError{Code: *envelope.Code}
	}
	raw := envelope.Data
	if field == "result" {
		raw = envelope.Result
	}
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, payload) != nil {
		return false, ErrUpstream
	}
	if cookies != nil {
		*cookies = resp.Cookies()
	}
	return false, nil
}

func setWebHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Origin", webOrigin)
	req.Header.Set("Referer", webOrigin+"/")
}
