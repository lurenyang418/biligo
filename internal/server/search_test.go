package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/bilibili"
)

func TestSearchUsesSignedFallbackAndCombinesMediaTypes(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Error("search should remain anonymous")
		}
		q := r.URL.Query()
		var body string
		switch r.URL.Path {
		case "/x/web-interface/search/type":
			switch q.Get("search_type") {
			case "bili_user":
				body = `{"code":-404}`
			case "media_bangumi":
				body = `{"code":0,"data":{"numResults":8,"numPages":3,"result":[{"title":"series","season_id":4001,"media_id":"401"}]}}`
			case "media_ft":
				body = `{"code":0,"data":{"numResults":4,"numPages":2,"result":[{"title":"film","season_id":"4002"}]}}`
			default:
				t.Errorf("unexpected search type: %v", q)
			}
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/web-interface/wbi/search/type":
			if q.Get("keyword") != "name" || q.Get("page") != "2" || len(q.Get("w_rid")) != 32 {
				t.Errorf("unexpected signed request: %v", q)
			}
			body = `{"code":0,"data":{"numResults":6,"result":[{"uname":"uploader","mid":"42","fans":17}]}}`
		default:
			t.Errorf("unexpected endpoint: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	unauth := httptest.NewRecorder()
	s.Handler().ServeHTTP(unauth, httptest.NewRequest("GET", "/api/search?keyword=name&search_type=bili_user", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("search allowed without authorization: %d", unauth.Code)
	}
	for _, tc := range []struct {
		query string
		code  int
		want  []string
	}{
		{"keyword=name&search_type=bili_user&page=2&page_size=2", 200, []string{`"mid":42`, `"num_pages":3`, `"follower":17`}},
		{"keyword=fixture&search_type=media_bangumi", 200, []string{`"season_id":"4001"`, `"season_id":"4002"`, `"total":12`, `"num_pages":3`}},
		{"keyword=fixture&search_type=other", 400, nil},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/search?"+tc.query, nil)
		req.Header.Set("Authorization", "fixture-token")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("%s: %d %s", tc.query, rec.Code, rec.Body)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s: missing %s in %s", tc.query, want, rec.Body)
			}
		}
	}
}

func TestFollowingsUsesOnlyTheConfiguredAccount(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	if err := db.SaveCredential(t.Context(), &bilibili.Credential{
		Sessdata: "fixture-session", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "42",
	}); err != nil {
		t.Fatal(err)
	}
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/relation/followings" || r.URL.Query().Get("vmid") != "42" ||
			!strings.Contains(r.Header.Get("Cookie"), "SESSDATA=fixture-session") {
			t.Errorf("incorrect followings request: %s", r.URL.Path)
		}
		body := `{"code":0,"data":{"total":1,"list":[{"mid":16,"uname":"fixture uploader","face":"cover","sign":"signature","official_verify":{"type":0,"desc":"verified"}}]}}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	for _, token := range []string{"", "fixture-token"} {
		req := httptest.NewRequest("GET", "/api/user/followings?vmid=999", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if token == "" && rec.Code != http.StatusUnauthorized {
			t.Fatalf("followings allowed without authorization: %d", rec.Code)
		}
		if token != "" && (rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"fixture uploader"`) ||
			!strings.Contains(rec.Body.String(), `"desc":"verified"`)) {
			t.Fatalf("followings: %d %s", rec.Code, rec.Body)
		}
	}
}
