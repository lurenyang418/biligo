package server

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"biligo/internal/bilibili"
)

func TestImageProxyFetchesCachesAndRevalidatesCover(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "i0.hdslb.com" || r.URL.Scheme != "https" {
			t.Fatalf("unexpected image origin: %s", r.URL.Host)
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("proxy forwarded inbound credentials")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded.Bytes()))}, nil
	}))
	call := func(method, address, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/proxy/image?url="+url.QueryEscape(address), nil)
		req.Header.Set("If-None-Match", etag)
		req.Header.Set("Authorization", "must-not-forward")
		req.Header.Set("Cookie", "private=fixture")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	address := "https://i0.hdslb.com/cover.png"
	rec := call(http.MethodGet, address, "")
	etag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("X-Image-Cache") != "MISS" || etag == "" || !bytes.Equal(rec.Body.Bytes(), encoded.Bytes()) {
		t.Fatalf("image proxy = %d %v", rec.Code, rec.Header())
	}
	rec = call(http.MethodGet, "//i0.hdslb.com/cover.png", "W/"+etag)
	if rec.Code != http.StatusNotModified || rec.Header().Get("X-Image-Cache") != "HIT" || rec.Body.Len() != 0 || calls != 1 {
		t.Fatalf("revalidation = %d %v, upstream calls %d", rec.Code, rec.Header(), calls)
	}
	rec = call(http.MethodHead, address, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || calls != 1 {
		t.Fatalf("HEAD = %d, upstream calls %d", rec.Code, calls)
	}
	clean := httptest.NewRequest(http.MethodPost, "/api/database/maintenance", strings.NewReader(`{"action":"clear_image_cache"}`))
	clean.Header.Set("Authorization", "fixture-token")
	clean.Header.Set("Content-Type", "application/json")
	cleanRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(cleanRec, clean)
	if cleanRec.Code != http.StatusOK {
		t.Fatalf("clear cache = %d %s", cleanRec.Code, cleanRec.Body)
	}
	rec = call(http.MethodGet, address, "")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Image-Cache") != "MISS" || calls != 2 {
		t.Fatalf("image cache was not cleared: %d %v", rec.Code, rec.Header())
	}
}

func TestImageProxyRejectsUntrustedOriginRedirectAndNonImageBody(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	calls := 0
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/redirect":
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://example.invalid/redirect-target"}},
				Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/markup":
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"image/png"}},
				Body: io.NopCloser(strings.NewReader("<html>not an image</html>"))}, nil
		default:
			t.Fatalf("unexpected fetch: %s", r.URL)
			return nil, nil
		}
	}))
	for _, tc := range []struct {
		address string
		status  int
	}{
		{"https://example.invalid/cover.png", http.StatusBadRequest},
		{"https://i0.hdslb.com/redirect", http.StatusBadGateway},
		{"https://i0.hdslb.com/markup", http.StatusBadGateway},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/proxy/image?url="+url.QueryEscape(tc.address), nil)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("proxy image %s: %d %s", tc.address, rec.Code, rec.Body)
		}
	}
	if calls != 2 {
		t.Fatalf("expected exactly two CDN requests, got %d", calls)
	}
}
