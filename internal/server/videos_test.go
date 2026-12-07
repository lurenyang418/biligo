package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"biligo/internal/bilibili"
	"biligo/internal/config"
	"biligo/internal/database"
)

func TestLegacyBangumiTitleUsesEpisodeAndCachesLookup(t *testing.T) {
	raw, path := newLegacyVideoFixture(t)
	if _, err := raw.Exec("UPDATE video SET ep_id=id WHERE id IN (4,5,8)"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(config.Config{}, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	calls := make(map[string]int)
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		episode := r.URL.Query().Get("ep_id")
		calls[episode]++
		if r.URL.Path != "/pgc/view/web/season" || (episode != "8" && episode != "4") {
			t.Errorf("unexpected upstream request: %s", r.URL)
		}
		body := `{"code":-404}`
		if episode == "8" {
			body = `{"code":0,"result":{"season_id":98,"title":"Exact season"}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	for _, tc := range []struct {
		path      string
		wantTitle bool
	}{
		{"/api/videos", true}, {"/api/videos/8", true},
		{"/api/videos/4", false}, {"/api/videos/4", false}, {"/api/videos/5", false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "legacy-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, `"bangumi_title"`) != tc.wantTitle ||
			(tc.wantTitle && !strings.Contains(body, `"bangumi_title":"Exact season"`)) {
			t.Fatalf("%s: HTTP %d %s", tc.path, rec.Code, body)
		}
	}
	if len(calls) != 2 || calls["8"] != 1 || calls["4"] != 1 {
		t.Fatalf("upstream episode lookups: %v", calls)
	}
}

func TestVideoListHTTPQuery(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	for _, tc := range []struct {
		path, token string
		want        int
	}{
		{"/api/videos", "", http.StatusUnauthorized},
		{"/api/videos?page=0&page_size=40&show_failed_only=true&resolution=1080&collection=9", "secret-token", http.StatusOK},
		{"/api/videos?page=0&page_size=0", "secret-token", http.StatusBadRequest},
		{"/api/videos?page=9223372036854775807&page_size=2", "secret-token", http.StatusBadRequest},
		{"/api/videos?favorite=2147483648", "secret-token", http.StatusBadRequest},
		{"/api/videos?page=-1", "secret-token", http.StatusBadRequest},
		{"/api/videos?show_failed_only=bad", "secret-token", http.StatusBadRequest},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", tc.token)
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got HTTP %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if tc.want == http.StatusOK {
				var got struct {
					StatusCode int `json:"status_code"`
					Data       struct {
						Videos     json.RawMessage `json:"videos"`
						TotalCount *int64          `json:"total_count"`
						Pending    *bool           `json:"file_size_stats_pending"`
					} `json:"data"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.StatusCode != http.StatusOK || string(got.Data.Videos) != "[]" ||
					got.Data.TotalCount == nil || *got.Data.TotalCount != 0 || got.Data.Pending == nil || *got.Data.Pending {
					t.Fatalf("unexpected response: %s", rec.Body)
				}
			}
		})
	}
}

func TestVideoDetailHTTPStatus(t *testing.T) {
	s, _ := newTestServer(t, "secret-token")
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/videos/123", http.StatusNotFound},
		{"/api/videos/2147483648", http.StatusBadRequest},
		{"/api/videos/nope", http.StatusBadRequest},
		{"/api/videos/proxy-stream", http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "secret-token")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s returned HTTP %d, want %d: %s", tc.path, rec.Code, tc.want, rec.Body)
		}
	}
}

func newLegacyVideoFixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hei.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	for _, name := range []string{"video_sources.sql", "videos.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "database", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(`INSERT INTO config_items VALUES ('auth_token', '"legacy-token"')`); err != nil {
		t.Fatal(err)
	}
	return raw, path
}

func TestVideoReadEndpointsWithLegacyRecords(t *testing.T) {
	raw, path := newLegacyVideoFixture(t)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(config.Config{}, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, tc := range []struct {
		path  string
		check func(*testing.T, json.RawMessage)
	}{
		{"/api/videos?favorite=1&sort_by=id&sort_order=asc&page=0&page_size=1", func(t *testing.T, raw json.RawMessage) {
			var result database.VideoList
			if err := json.Unmarshal(raw, &result); err != nil || result.TotalCount != 2 || len(result.Videos) != 1 || result.Videos[0].ID != 1 {
				t.Fatalf("unexpected filtered video list: %s, error: %v", raw, err)
			}
		}},
		{"/api/videos/5", func(t *testing.T, raw json.RawMessage) {
			var result database.VideoDetail
			if err := json.Unmarshal(raw, &result); err != nil || result.Video.ID != 5 || len(result.Pages) != 2 || result.Source == nil || !result.Source.SplitChapters {
				t.Fatalf("unexpected video detail: %s, error: %v", raw, err)
			}
		}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, tc.path, nil)
			request.Header.Set("Authorization", "legacy-token")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, request)
			var response struct {
				StatusCode int             `json:"status_code"`
				Data       json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || response.StatusCode != http.StatusOK {
				t.Fatalf("unexpected API response: %d %s, error: %v", rec.Code, rec.Body, err)
			}
			tc.check(t, response.Data)
		})
	}
}
