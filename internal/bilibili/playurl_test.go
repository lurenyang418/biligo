package bilibili

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWBIRequestSignature(t *testing.T) {
	query := signWBI(url.Values{"foo": {"one one four!"}, "bar": {"五一四"}, "baz": {"1919810"}},
		"ea1db124af3c7062474693fa704f4ff8", time.Unix(1702204169, 0))
	if query.Get("w_rid") != "04e50b58980e3e3cee8cbc0cc4c1c530" || query.Get("foo") != "one one four" {
		t.Fatalf("unexpected signature or encoding: %s", query.Encode())
	}
}

func TestPlayURLsKeepsDASHStreamsAndValidatedCDNAlternates(t *testing.T) {
	client := New(transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			return fakeReply(200, `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`), nil
		case "/x/player/wbi/playurl":
			q := r.URL.Query()
			if q.Get("bvid") != "BV1abcdefgh2" || q.Get("cid") != "42" || q.Get("fnval") != "4048" || len(q.Get("w_rid")) != 32 {
				t.Fatalf("unexpected play URL request params: %s", r.URL.Path)
			}
			return fakeReply(200, `{"code":0,"data":{"dash":{"video":[{"id":80,"codecid":7,
				"baseUrl":"https://media.bilivideo.com/v",
				"backup_url":["//alt.bilivideo.cn/v","https://bilivideo.com.invalid/forbidden"]}],
				"audio":[{"id":30280,"base_url":"https://media.bilivideo.com/a"}],
				"flac":{"audio":{"id":30251,"base_url":"https://media.bilivideo.com/lossless"}}}}}`), nil
		default:
			t.Fatalf("unexpected API path: %s", r.URL.Path)
			return nil, nil
		}
	}))
	streams, err := client.PlayURLs(context.Background(), sampleCredential(), "BV1abcdefgh2", 42)
	if err != nil || len(streams.Video) != 1 || len(streams.Audio) != 2 ||
		strings.Join(streams.Video[0].URLs(), ",") != "https://media.bilivideo.com/v,https://alt.bilivideo.cn/v" {
		t.Fatalf("unexpected media streams: %+v %v", streams, err)
	}
	if _, err := client.PlayURLs(context.Background(), sampleCredential(), "BV1abcdefgh2", 0); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid CID: %v", err)
	}
}

func TestBangumiPlaybackRejectsPreviewAndPermissionErrors(t *testing.T) {
	for _, body := range []string{
		`{"code":-10403,"message":"fixture permission denied"}`,
		`{"code":0,"result":{"is_preview":1,"dash":{"video":[{"id":80,"codecid":7,"baseUrl":"https://fixture.bilivideo.com/preview"}]}}}`,
		`{"code":0,"result":{"is_preview":true,"durl":[{"url":"https://fixture.bilivideo.com/preview"}]}}`,
	} {
		client := New(transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/pgc/player/web/playurl" || r.URL.Query().Get("ep_id") != "9007199254741015" || r.URL.Query().Get("cid") != "42" {
				t.Errorf("unexpected episode playback request: %v", r.URL)
			}
			return fakeReply(http.StatusOK, body), nil
		}))
		streams, err := client.BangumiPlayURLs(t.Context(), sampleCredential(), "9007199254741015", 42)
		if !errors.Is(err, ErrEpisodeAccess) || len(streams.Video)+len(streams.Progressive) != 0 {
			t.Fatalf("preview or denied episode exposed streams: %+v (%v)", streams, err)
		}
	}
}

func TestPugvPlaybackRequiresFullStream(t *testing.T) {
	for _, body := range []string{
		`{"code":-10403,"message":"fixture permission denied"}`,
		`{"code":0,"data":{"is_preview":true,"dash":{"video":[{"id":80,"base_url":"https://fixture.bilivideo.com/preview"}]}}}`,
		`{"code":0,"data":{"dash":{"video":[]}}}`,
	} {
		client := New(transportFunc(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query()
			if r.URL.Path != "/pugv/player/web/playurl" || q.Get("avid") != "9007199254741013" || q.Get("ep_id") != "88" || q.Get("cid") != "42" {
				t.Errorf("unexpected course playback request: %v", r.URL)
			}
			return fakeReply(http.StatusOK, body), nil
		}))
		streams, err := client.PugvPlayURLs(t.Context(), sampleCredential(), "av9007199254741013", "88", 42)
		if !errors.Is(err, ErrEpisodeAccess) || len(streams.Video)+len(streams.Audio)+len(streams.Progressive) != 0 {
			t.Fatalf("inaccessible lesson exposed streams: %+v (%v)", streams, err)
		}
	}
}

func TestPlayURLReportsChargeAccessDenial(t *testing.T) {
	for _, body := range []string{`{"code":87007}`, `{"code":87008}`} {
		client := New(transportFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				return fakeReply(http.StatusOK, `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`), nil
			case "/x/player/wbi/playurl":
				return fakeReply(http.StatusOK, body), nil
			default:
				t.Fatalf("unexpected endpoint: %s", r.URL.Path)
				return nil, nil
			}
		}))
		streams, err := client.PlayURLs(t.Context(), sampleCredential(), "BV1abcdefgh2", 42)
		if !errors.Is(err, ErrChargeAccess) || len(streams.Video)+len(streams.Audio)+len(streams.Progressive) != 0 {
			t.Fatalf("permission error did not stop stream resolution: %+v (%v)", streams, err)
		}
	}
}
