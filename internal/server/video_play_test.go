package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/bilibili"
)

func TestVTTTimestamp(t *testing.T) {
	for _, tc := range []struct {
		seconds float64
		want    string
	}{
		{0, "00:00:00.000"},
		{1.2346, "00:00:01.235"},
		{61.002, "00:01:01.002"},
		{3600.5, "01:00:00.500"},
		{-1, "00:00:00.000"},
	} {
		if got := vttTimestamp(tc.seconds); got != tc.want {
			t.Errorf("vttTimestamp(%v) = %q, want %q", tc.seconds, got, tc.want)
		}
	}
}

func TestPlaybackPolicyRevalidatesCacheAfterGlobalFilterChanges(t *testing.T) {
	s, db := newTestServer(t, "play-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO video(id,bvid,name) VALUES(1,'BV1abcdefgh2','fixture');
		INSERT INTO page(id,video_id,pid,cid) VALUES(1,1,1,42);`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.bili = bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		body := `{"code":-404}`
		switch req.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/player/wbi/playurl":
			calls++
			body = `{"code":0,"data":{"dash":{"video":[
				{"id":80,"codecid":7,"baseUrl":"https://cdn.bilivideo.com/high"},
				{"id":64,"codecid":12,"baseUrl":"https://cdn.bilivideo.com/lower"}],
				"audio":[{"id":30280,"baseUrl":"https://cdn.bilivideo.com/audio"}]}}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func() string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/videos/1/play-info", nil)
		req.Header.Set("Authorization", "play-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success":true`) {
			t.Fatalf("playback = %d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if body := call(); !strings.Contains(body, "/high") || !strings.Contains(body, "/lower") {
		t.Fatalf("initial playback streams: %s", body)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{"video_max_quality": json.RawMessage(`"Quality720p"`)}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if body := call(); strings.Contains(body, "/high") || !strings.Contains(body, "/lower") || strings.Contains(body, `"policy"`) {
			t.Fatalf("filtered playback streams: %s", body)
		}
	}
	if calls != 2 {
		t.Fatalf("expected one fetch per playback policy, got %d", calls)
	}
}
