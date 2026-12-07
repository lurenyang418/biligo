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
	"strings"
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
		{"full absolute path", "GET", "/api/videos/stream/1", "", 200, "video/mp4", "", "0123456789"},
		{"open range", "GET", "/api/videos/stream/1", "bytes=6-", 206, "video/mp4", "bytes 6-9/10", "6789"},
		{"suffix range", "GET", "/api/videos/stream/1", "bytes=-3", 206, "video/mp4", "bytes 7-9/10", "789"},
		{"invalid range", "GET", "/api/videos/stream/1", "bytes=50-80", 416, "", "bytes */10", ""},
		{"head", "HEAD", "/api/videos/stream/1", "bytes=2-3", 206, "video/mp4", "bytes 2-3/10", ""},
		{"locked audio", "GET", "/api/videos/stream/2", "", 403, "text/plain; charset=utf-8", "", "充电视频未充电"},
		{"unlisted extension", "GET", "/api/videos/stream/3", "", 404, "", "", ""},
		{"outside symlink", "GET", "/api/videos/stream/4", "", 404, "", "", ""},
		{"outside absolute", "GET", "/api/videos/stream/5", "", 404, "", "", ""},
		{"BVID uses directory", "GET", "/api/videos/stream/BV5", "", 200, "video/mp4", "", "abcde"},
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

func TestLocalSubtitlesFollowTheSelectedPageAndRequireAuthentication(t *testing.T) {
	s, db := newTestServer(t, "captions-token")
	if err := db.InitializeCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO video(id,bvid,name) VALUES(1,'BV1abcdefgh2','fixture'),(3,'BV1abcdefgh3','collision');
		INSERT INTO page(id,video_id,pid,cid,path) VALUES(1,1,1,4,'clip.mp4'),(2,1,2,5,'clip2.mp4'),(4,1,3,6,'locked.mp4');
		UPDATE video SET path='clip2.mp4' WHERE id=3;`); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		"clip.mp4": "first media", "clip2.mp4": "second media", "locked.mp4": "",
		"clip.zh-CN.srt": "\ufeff1\r\n00:00:00,500 --> 00:00:02,750\r\n<b>你好</b> & welcome <script>\r\n\r\n",
		"clip.ai-en.srt": "1\n00:00:01,000 --> 00:00:02,000\nHello\n\n",
		"clip2.srt":      "1\n00:00:01,000 --> 00:00:02,000\nSecond page\n\n",
		"clip.fake.srt":  "misleading text",
		"locked.en.srt":  "1\n00:00:01,000 --> 00:00:02,000\nHidden text\n\n",
	} {
		if err := os.WriteFile(filepath.Join(s.cfg.MediaDir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "external.srt")
	if err := os.WriteFile(outside, []byte("1\n00:00:01,000 --> 00:00:02,000\nOutside text\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.cfg.MediaDir, "clip.ja.srt")); err != nil {
		t.Fatal(err)
	}
	call := func(key, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/pages/"+key+"/subtitles", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := call("1", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("subtitle data was accessible without authorization: %d", rec.Code)
	}
	if rec := call("3", "captions-token"); rec.Code != http.StatusNotFound {
		t.Fatalf("matched video ID instead of page ID: %d %s", rec.Code, rec.Body)
	}
	if rec := call("4", "captions-token"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Fatalf("returned subtitles for a locked media file: %d %s", rec.Code, rec.Body)
	}
	read := func(page string) []localSubtitleTrack {
		t.Helper()
		rec := call(page, "captions-token")
		var response struct {
			Data []localSubtitleTrack `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); rec.Code != 200 || err != nil || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("subtitle response: %d %s (%v)", rec.Code, rec.Body, err)
		}
		return response.Data
	}
	tracks := read("1")
	if len(tracks) != 2 || tracks[0].Tag != "ai-en" || tracks[0].Language != "en" || tracks[1].Tag != "zh-CN" ||
		tracks[1].WebVTT != "WEBVTT\n\n00:00:00.500 --> 00:00:02.750\n你好 &amp; welcome &lt;script&gt;\n\n" {
		t.Fatalf("unexpected first page subtitles: %+v", tracks)
	}
	if tracks := read("2"); len(tracks) != 1 || tracks[0].Tag != "und" || !strings.Contains(tracks[0].WebVTT, "Second page") {
		t.Fatalf("unexpected second page subtitles: %+v", tracks)
	}
}
