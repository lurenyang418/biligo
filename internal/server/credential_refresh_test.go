package server

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/bilibili"
)

func TestCredentialRefreshResumesConfirmationWithoutRotatingTwice(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	const oldSession = "fixture-old-session"
	const newSession = "fixture-new-session"
	const oldToken = "fixture-old-refresh"
	const newToken = "fixture-new-refresh"
	old := bilibili.Credential{
		Sessdata: oldSession, BiliJCT: "fixture-old-csrf", Buvid3: "fixture-device",
		DedeUserID: "42", ACTimeValue: oldToken,
	}
	if err := db.SaveCredential(ctx, &old); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	call := func(token, body string, code int, fields ...string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/credential/test-refresh", strings.NewReader(body))
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		content := rec.Body.String()
		if rec.Code != code || strings.Contains(content, oldSession) || strings.Contains(content, newSession) ||
			strings.Contains(content, oldToken) || strings.Contains(content, newToken) {
			t.Fatalf("refresh response: %d %s", rec.Code, content)
		}
		for _, fragment := range fields {
			if !strings.Contains(content, fragment) {
				t.Fatalf("refresh response missing %q: %s", fragment, content)
			}
		}
	}
	const token = "fixture-token"
	var prechecks, rotations, confirmations int
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		cookie, err := r.Cookie("SESSDATA")
		if err != nil {
			t.Fatal("missing session cookie")
		}
		headers := make(http.Header)
		result := `{"code":0}`
		switch {
		case r.URL.Host == "passport.bilibili.com" && strings.HasSuffix(r.URL.Path, "/cookie/info"):
			prechecks++
			result = `{"code":0,"data":{"refresh":false,"timestamp":1796334000000}}`
		case r.URL.Host == "www.bilibili.com" && strings.HasPrefix(r.URL.Path, "/correspond/1/"):
			key, err := hex.DecodeString(strings.TrimPrefix(r.URL.Path, "/correspond/1/"))
			if err != nil || len(key) != 128 || cookie.Value != oldSession {
				t.Fatal("invalid correspond challenge request")
			}
			result = `<html><div id="1-name">fixture-refresh-csrf</div></html>`
		case r.URL.Host == "passport.bilibili.com" && strings.HasSuffix(r.URL.Path, "/cookie/refresh"):
			rotations++
			call(token, `{"force":true}`, http.StatusOK, `"error_type":"Busy"`)
			if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || cookie.Value != oldSession ||
				r.Form.Get("csrf") != "fixture-old-csrf" || r.Form.Get("refresh_csrf") != "fixture-refresh-csrf" ||
				r.Form.Get("refresh_token") != oldToken || r.Form.Get("source") != "main_web" {
				t.Fatal("unexpected credential rotation request")
			}
			headers.Add("Set-Cookie", "SESSDATA="+newSession+"; Secure; HttpOnly")
			headers.Add("Set-Cookie", "bili_jct=fixture-new-csrf")
			headers.Add("Set-Cookie", "DedeUserID=42")
			result = `{"code":0,"data":{"refresh_token":"fixture-new-refresh"}}`
		case r.URL.Host == "passport.bilibili.com" && strings.HasSuffix(r.URL.Path, "/confirm/refresh"):
			confirmations++
			credential, dbErr := db.Credential(ctx)
			if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || cookie.Value != newSession ||
				r.Form.Get("csrf") != "fixture-new-csrf" || r.Form.Get("refresh_token") != oldToken ||
				dbErr != nil || credential.Sessdata != newSession || credential.ACTimeValue != newToken {
				t.Fatal("confirmation must use the persisted replacement and preceding token")
			}
			if confirmations == 1 {
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(oldToken))}, nil
			}
		default:
			t.Fatalf("unexpected refresh path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(result))}, nil
	}))
	call("", `{}`, http.StatusUnauthorized)
	call(token, `{}`, http.StatusOK, `"stage":"precheck_not_needed"`)
	call(token, `{"force":true}`, http.StatusOK, `"stage":"confirm_refresh"`, `"should_retry":true`)
	call(token, `{"force":true}`, http.StatusOK, `"stage":"force_completed"`, `"success":true`)
	if prechecks != 2 || rotations != 1 || confirmations != 2 {
		t.Fatalf("unexpected stage counts: %d %d %d", prechecks, rotations, confirmations)
	}
	var pending int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM config_items WHERE key_name LIKE 'biligo_credential_%'`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("leftover credential refresh state: %d %v", pending, err)
	}
}
