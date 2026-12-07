package bilibili

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeReply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func sampleCredential() Credential {
	return Credential{Sessdata: "synthetic%2Ccookie", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "9007199254740993", ACTimeValue: "fixture-refresh"}
}

func TestClientFavoriteAndVideoContracts(t *testing.T) {
	cred := sampleCredential()
	api := New(transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.bilibili.com" || r.Method != http.MethodGet || r.Header.Get("Origin") != webOrigin {
			t.Fatalf("unexpected request target: %s", r.URL.Path)
		}
		cookie, err := r.Cookie("SESSDATA")
		if err != nil || cookie.Value != cred.Sessdata {
			t.Fatal("missing configured session cookie")
		}
		switch r.URL.Path {
		case "/x/web-interface/nav":
			return fakeReply(200, `{"code":0,"data":{"mid":9007199254740993,"uname":"fixture","face":"https://example.invalid/avatar.jpg","isLogin":true}}`), nil
		case "/x/v3/fav/folder/created/list-all":
			if r.URL.Query().Get("up_mid") != "9007199254740993" {
				t.Fatal("lost user ID precision")
			}
			return fakeReply(200, `{"code":0,"data":{"list":null}}`), nil
		case "/x/v3/fav/folder/info":
			if r.URL.Query().Get("media_id") != "9007199254740995" {
				t.Fatal("incorrect folder ID")
			}
			return fakeReply(200, `{"code":0,"data":{"id":9007199254740995,"title":"fixture"}}`), nil
		case "/x/v3/fav/resource/list":
			q := r.URL.Query()
			if q.Get("platform") != "web" || q.Get("ps") != "20" || q.Get("pn") != "2" || q.Get("order") != "mtime" || q.Get("media_id") != "9007199254740995" {
				t.Fatal("favorite pagination parameters differ")
			}
			return fakeReply(200, `{"code":0,"data":{"has_more":true,"medias":[{"type":21,"title":"collection"},{"type":24,"title":"PGC"},{"type":2,"bvid":"BV1abcdefgh2","title":"fixture","id":9007199254740997}]}}`), nil
		case "/x/web-interface/view":
			if r.URL.Query().Get("bvid") != "BV1abcdefgh2" {
				t.Fatal("unexpected BVID")
			}
			return fakeReply(200, `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","title":"fixture","pages":[{"cid":99,"part":"one"}]}}`), nil
		case "/x/player/pagelist":
			if r.URL.Query().Get("aid") != "3" {
				t.Fatal("unexpected AID")
			}
			return fakeReply(200, `{"code":0,"data":[{"cid":99,"part":"one"}]}`), nil
		default:
			t.Fatalf("unexpected upstream path: %s", r.URL.Path)
		}
		return nil, nil
	}))
	ctx := context.Background()
	if user, err := api.CurrentUser(ctx, cred); err != nil || user.ID != 9007199254740993 {
		t.Fatalf("current user: %+v %v", user, err)
	}
	if folders, err := api.FavoriteFolders(ctx, cred, 0); err != nil || folders == nil || len(folders) != 0 {
		t.Fatalf("empty favorites: %v %v", folders, err)
	}
	if folder, err := api.Favorite(ctx, cred, 9007199254740995); err != nil || folder.ID != 9007199254740995 {
		t.Fatalf("favorite: %+v %v", folder, err)
	}
	if page, err := api.FavoriteVideos(ctx, cred, 9007199254740995, 2); err != nil || !page.More || len(page.Videos) != 1 || page.Videos[0].ID != 9007199254740997 {
		t.Fatalf("favorite page: %+v %v", page, err)
	}
	if video, err := api.Video(ctx, cred, "BV1abcdefgh2"); err != nil || len(video.Pages) != 1 || video.Pages[0].CID != 99 {
		t.Fatalf("view: %+v %v", video, err)
	}
	if pages, err := api.Pages(ctx, cred, "av3"); err != nil || len(pages) != 1 || pages[0].CID != 99 {
		t.Fatalf("pagelist: %+v %v", pages, err)
	}
	if _, err := api.Video(ctx, cred, "https://example.invalid"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid video ID: %v", err)
	}
}

func TestUpstreamRetryClassificationAndRedirect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
		count  int
	}{
		{"temporary gateway", 502, "", nil, 2},
		{"HTTP limit", 429, "", ErrRestricted, 1},
		{"API rejection", 200, `{"code":-412,"message":"fixture"}`, ErrRestricted, 1},
		{"expired login", 200, `{"code":-101}`, ErrCredential, 1},
		{"redirect", 302, "", ErrUpstream, 1},
		{"malformed response", 200, `{"code":0,"data":[]}`, ErrUpstream, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			api := New(transportFunc(func(r *http.Request) (*http.Response, error) {
				count++
				if count == 2 && tc.want == nil {
					return fakeReply(200, `{"code":0,"data":{"mid":1}}`), nil
				}
				res := fakeReply(tc.status, tc.body)
				if tc.status == 302 {
					res.Header.Set("Location", "https://other.example/redirect")
				}
				return res, nil
			}))
			_, err := api.CurrentUser(context.Background(), sampleCredential())
			if !errors.Is(err, tc.want) || count != tc.count {
				t.Fatalf("got %v after %d requests", err, count)
			}
		})
	}
}
