package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
)

type upstreamFixture func(*http.Request) (*http.Response, error)

func (f upstreamFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBiliCredentialAndFavoritesHTTP(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/web-interface/nav", "/x/v3/fav/folder/created/list-all", "/x/v3/fav/folder/info":
		default:
			t.Fatalf("unexpected Bilibili route %s", r.URL.Path)
		}
		cookie, err := r.Cookie("SESSDATA")
		if err != nil || cookie.Value != "fixture-session" {
			t.Fatal("saved credential not sent upstream")
		}
		body := `{"code":0,"data":{"mid":9007199254740993,"uname":"fixture"}}`
		if strings.HasSuffix(r.URL.Path, "created/list-all") {
			body = `{"code":0,"data":{"list":[{"id":9007199254740995,"fid":9007199254740997,"title":"fixture","media_count":5}]}}`
		}
		if strings.HasSuffix(r.URL.Path, "folder/info") {
			body = `{"code":0,"data":{"id":9007199254740995,"title":"fixture"}}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	cred := `{"sessdata":"fixture-session","bili_jct":"fixture-csrf","buvid3":"fixture-device","dedeuserid":"9007199254740993"}`
	for _, tc := range []struct{ method, path string }{{"PUT", "/api/credential"}, {"GET", "/api/auth/current-user"}, {"POST", "/api/auth/clear-credential"}} {
		if rec := request(tc.method, tc.path, "", cred); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s has no auth: %d", tc.path, rec.Code)
		}
	}
	if rec := request("PUT", "/api/credential", "secret-token", cred); rec.Code != http.StatusOK {
		t.Fatalf("save: %s", rec.Body)
	}
	var history string
	if err := db.SQL.QueryRow("SELECT new_value FROM config_changes WHERE key_name='credential'").Scan(&history); err != nil || history != `"[redacted]"` {
		t.Fatalf("credential history policy: %v", err)
	}
	for _, tc := range []struct{ path, contains string }{
		{"/api/auth/current-user", `"user_id":"9007199254740993"`},
		{"/api/user/favorites", `"id":"9007199254740995"`},
		{"/api/user/42/favorites", `"fid":"9007199254740997"`},
		{"/api/favorite/9007199254740995/validate", `"valid":true`},
	} {
		rec := request("GET", tc.path, "secret-token", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.contains) {
			t.Fatalf("%s got %d: %s", tc.path, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "fixture-session") {
			t.Fatal("credential in response")
		}
	}
	if rec := request("POST", "/api/auth/clear-credential", "secret-token", ""); rec.Code != http.StatusOK {
		t.Fatalf("clear: %s", rec.Body)
	}
	if rec := request("GET", "/api/auth/current-user", "secret-token", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("after credential removal: %s", rec.Body)
	}
}

func TestBiliQRSessionPersistsOnlyAfterConfirmation(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	polls := 0
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		body := ""
		headers := make(http.Header)
		switch r.URL.Path {
		case "/x/passport-login/web/qrcode/generate":
			if r.URL.Host != "passport.bilibili.com" {
				t.Fatal("wrong passport origin")
			}
			body = `{"code":0,"data":{"url":"https://www.bilibili.com/h5/mutual-login?fixture=1","qrcode_key":"upstream-key"}}`
		case "/x/passport-login/web/qrcode/poll":
			if r.URL.Query().Get("qrcode_key") != "upstream-key" {
				t.Fatal("incorrect upstream session")
			}
			polls++
			if polls == 1 {
				body = `{"code":0,"data":{"code":86101}}`
				break
			}
			body = `{"code":0,"data":{"code":0,"refresh_token":"fixture-refresh"}}`
			headers.Add("Set-Cookie", "SESSDATA=fixture-session; Secure; HttpOnly")
			headers.Add("Set-Cookie", "bili_jct=fixture-csrf; Secure")
			headers.Add("Set-Cookie", "DedeUserID=42; Secure")
		case "/x/frontend/finger/spi":
			if r.Header.Get("Cookie") != "" {
				t.Fatal("device lookup should not send an account cookie")
			}
			body = `{"code":0,"data":{"b_3":"fixture-device","b_4":"fixture-device-4"}}`
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"mid":42,"uname":"fixture-user","isLogin":true}}`
		default:
			t.Fatalf("unexpected QR upstream request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		assertDocumentedResponse(t, s, method, strings.SplitN(path, "?", 2)[0], rec)
		return rec
	}
	path := "/api/auth/qr/generate"
	if got := call("POST", path, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("QR without authentication: %d", got.Code)
	}
	got := call("POST", path, "secret-token")
	var envelope struct {
		Data struct {
			ID string `json:"session_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &envelope); err != nil || got.Code != 200 || envelope.Data.ID == "" ||
		strings.Contains(got.Body.String(), "upstream-key") {
		t.Fatalf("generate QR response: %s %v", got.Body, err)
	}
	id := envelope.Data.ID
	poll := "/api/auth/qr/poll?session_id=" + id
	containsStatus := func(response *httptest.ResponseRecorder, status string) bool {
		return response.Code == 200 && strings.Contains(response.Body.String(), `"status":"`+status+`"`)
	}
	if got := call("GET", poll, "secret-token"); !containsStatus(got, "pending") {
		t.Fatalf("pending: %s", got.Body)
	}
	if has, err := db.HasCredential(context.Background()); err != nil || has {
		t.Fatalf("unconfirmed credential: %t %v", has, err)
	}
	if got := call("GET", poll, "secret-token"); got.Code != http.StatusTooManyRequests {
		t.Fatalf("poll throttling: %d", got.Code)
	}
	s.qr.Lock()
	session := s.qr.sessions[id]
	session.nextPoll = time.Time{}
	s.qr.sessions[id] = session
	s.qr.Unlock()
	if got := call("GET", poll, "secret-token"); !containsStatus(got, "confirmed") || !strings.Contains(got.Body.String(), "fixture-user") ||
		strings.Contains(got.Body.String(), "fixture-session") {
		t.Fatalf("confirmed: %s", got.Body)
	}
	if cred, err := db.Credential(context.Background()); err != nil || cred.DedeUserID != "42" || cred.Buvid3 != "fixture-device" {
		t.Fatalf("confirmed credential was not saved: %v", err)
	}
	if got := call("GET", poll, "secret-token"); !containsStatus(got, "confirmed") || polls != 2 {
		t.Fatalf("confirmed status was not reused: %s", got.Body)
	}
	if got := call("POST", "/api/auth/clear-credential", "secret-token"); got.Code != 200 {
		t.Fatalf("clear: %s", got.Body)
	}
	if got := call("GET", poll, "secret-token"); !containsStatus(got, "expired") || polls != 2 {
		t.Fatalf("cleared QR session remained active: %s", got.Body)
	}
}
