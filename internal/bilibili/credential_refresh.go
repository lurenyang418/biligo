package bilibili

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Bilibili's public key for the cookie refresh timestamp challenge.
const correspondPublicKey = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDLgd2OAkcGVtoE3ThUREbio0Eg
Uc/prcajMKXvkCKFCWhJYJcLkcM2DKKcSeFpD/j6Boy538YXnR6VhcuUJOhH2x71
nzPjfdTcqMz7djHum0qSZA0AyCBDABUqCrfNgCiJ00Ra7GmRj+YCK1NJEuewlb40
JNrRuoEUXpabUzGB8QIDAQAB
-----END PUBLIC KEY-----`

var correspondCSRF = regexp.MustCompile(`<div\s+id=["']1-name["']\s*>\s*([a-zA-Z0-9_-]{1,256})\s*</div>`)

type RefreshError struct {
	Stage string
	Err   error
}

func (e *RefreshError) Error() string { return e.Err.Error() }
func (e *RefreshError) Unwrap() error { return e.Err }

// RotateCredential obtains the replacement cookies. The caller must persist
// them before passing them to ConfirmCredential.
func (c *Client) RotateCredential(ctx context.Context, current Credential, force bool) (*Credential, error) {
	if err := current.Normalize(); err != nil || current.ACTimeValue == "" {
		return nil, &RefreshError{"field_check", ErrCredential}
	}
	var info struct {
		Refresh   *bool `json:"refresh"`
		Timestamp int64 `json:"timestamp"`
	}
	body, _, err := c.refreshRequest(ctx, passportOrigin+"/x/passport-login/web/cookie/info", current, nil)
	if err == nil {
		err = refreshResult(body, &info)
	}
	switch {
	case errors.Is(err, ErrCredential):
		// The upstream accepts a still-valid refresh token when the old session has expired.
	case err != nil:
		return nil, &RefreshError{"refresh_precheck", err}
	case info.Refresh == nil:
		return nil, &RefreshError{"refresh_precheck", ErrUpstream}
	case !force && !*info.Refresh:
		return nil, nil
	}
	if info.Timestamp <= 0 {
		info.Timestamp = time.Now().Add(-20 * time.Second).UnixMilli()
	}
	path, err := correspondPath(info.Timestamp)
	if err != nil {
		return nil, &RefreshError{"refresh_csrf", err}
	}
	body, _, err = c.refreshRequest(ctx, webOrigin+"/correspond/1/"+path, current, nil)
	if err != nil {
		return nil, &RefreshError{"refresh_csrf", err}
	}
	match := correspondCSRF.FindSubmatch(body)
	if len(match) != 2 {
		return nil, &RefreshError{"refresh_csrf", ErrUpstream}
	}
	form := url.Values{
		"csrf": {current.BiliJCT}, "refresh_csrf": {string(match[1])},
		"refresh_token": {current.ACTimeValue}, "source": {"main_web"},
	}
	result, cookies, err := c.refreshRequest(ctx, passportOrigin+"/x/passport-login/web/cookie/refresh", current, form)
	var data struct {
		Token string `json:"refresh_token"`
	}
	if err == nil {
		err = refreshResult(result, &data)
	}
	if err != nil {
		return nil, &RefreshError{"refresh_cookie", err}
	}

	next := Credential{ACTimeValue: data.Token, Buvid3: current.Buvid3, Buvid4: current.Buvid4,
		DedeUserIDChecksum: current.DedeUserIDChecksum}
	for _, cookie := range cookies {
		switch cookie.Name {
		case "SESSDATA":
			next.Sessdata = cookie.Value
		case "bili_jct":
			next.BiliJCT = cookie.Value
		case "DedeUserID":
			next.DedeUserID = cookie.Value
		case "DedeUserID__ckMd5":
			next.DedeUserIDChecksum = &cookie.Value
		}
	}
	if next.Normalize() != nil || next.ACTimeValue == "" || next.DedeUserID != current.DedeUserID {
		return nil, &RefreshError{"refresh_cookie", ErrUpstream}
	}
	return &next, nil
}

func (c *Client) ConfirmCredential(ctx context.Context, next Credential, oldToken string) error {
	body, _, err := c.refreshRequest(ctx, passportOrigin+"/x/passport-login/web/confirm/refresh", next,
		url.Values{"csrf": {next.BiliJCT}, "refresh_token": {oldToken}})
	if err == nil {
		err = refreshResult(body, nil)
	}
	if err != nil {
		return &RefreshError{"confirm_refresh", err}
	}
	return nil
}

func correspondPath(timestamp int64) (string, error) {
	block, _ := pem.Decode([]byte(correspondPublicKey))
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", ErrUpstream
	}
	publicKey, ok := key.(*rsa.PublicKey)
	if !ok {
		return "", ErrUpstream
	}
	encrypted, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, publicKey, []byte("refresh_"+strconv.FormatInt(timestamp, 10)), nil)
	if err != nil {
		return "", ErrUpstream
	}
	return hex.EncodeToString(encrypted), nil
}

func (c *Client) refreshRequest(ctx context.Context, address string, cred Credential, form url.Values) ([]byte, []*http.Cookie, error) {
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, nil, ErrUpstream
	}
	setWebHeaders(req)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if err := cred.setCookies(req); err != nil {
		return nil, nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, ErrUpstream
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusPreconditionFailed:
		return nil, nil, ErrRestricted
	default:
		return nil, nil, fmt.Errorf("%w (HTTP %d)", ErrUpstream, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return nil, nil, ErrUpstream
	}
	return raw, resp.Cookies(), nil
}

func refreshResult(body []byte, data any) error {
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Code == nil {
		return ErrUpstream
	}
	switch *envelope.Code {
	case 0:
	case -101:
		return ErrCredential
	case -352, -412, -509:
		return ErrRestricted
	default:
		return &APIError{Code: *envelope.Code}
	}
	if data != nil && (len(envelope.Data) == 0 || string(envelope.Data) == "null" || json.Unmarshal(envelope.Data, data) != nil) {
		return ErrUpstream
	}
	return nil
}
