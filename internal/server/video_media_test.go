package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"biligo/internal/config"
	"biligo/internal/database"
)

func TestLocalPlaybackAndCover(t *testing.T) {
	raw, dbPath := newLegacyVideoFixture(t)
	media := t.TempDir()
	for name, contents := range map[string]string{
		"clip.mp4": "0123456789", "preview.JPG": "image", "locked.m4a": "", "other.txt": "text",
		"series/clip.mp4": "abcde", "series/Season02-poster.jpg": "poster",
	} {
		path := filepath.Join(media, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("UPDATE page SET path=?, image=? WHERE id=1", filepath.Join(media, "clip.mp4"), "preview.JPG"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE page SET path='locked.m4a' WHERE id=2;
		UPDATE page SET path='other.txt' WHERE id=3;
		UPDATE video SET path='series', season_number=2, ep_id='123' WHERE id=5;`); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(media, "outside.mp4")); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE page SET path='outside.mp4' WHERE id=4; UPDATE page SET path=? WHERE id=5", outside); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(config.Config{MediaDir: media}, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, tc := range []struct {
		name, method, path, inputRange      string
		status                              int
		contentType, contentRange, wantBody string
	}{
		{"cover first page", "GET", "/api/videos/1/cover", "", 200, "image/jpeg", "", "image"},
		{"cover season", "GET", "/api/videos/5/cover", "", 200, "image/jpeg", "", "poster"},
		{"missing cover", "GET", "/api/videos/999/cover", "", 404, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.inputRange != "" {
				req.Header.Set("Range", tc.inputRange)
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.status ||
				(tc.contentType != "" && rec.Header().Get("Content-Type") != tc.contentType) ||
				rec.Header().Get("Content-Range") != tc.contentRange ||
				(tc.status != 416 && rec.Body.String() != tc.wantBody) {
				t.Fatalf("got %d, headers %v, body %q", rec.Code, rec.Header(), rec.Body.String())
			}
			if tc.method == "HEAD" && rec.Header().Get("Content-Length") != "2" {
				t.Fatalf("HEAD content length: %s", rec.Header().Get("Content-Length"))
			}
		})
	}

	path := "/api/videos/5/bvid"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("BVID route must require authentication: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "legacy-token")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var link struct {
		Data struct {
			BVID        string `json:"bvid"`
			BilibiliURL string `json:"bilibili_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil || rec.Code != http.StatusOK ||
		link.Data.BVID != "BV5" || link.Data.BilibiliURL != "https://www.bilibili.com/cheese/play/ep123" {
		t.Fatalf("unexpected BVID response: HTTP %d %s (%v)", rec.Code, rec.Body, err)
	}
}
