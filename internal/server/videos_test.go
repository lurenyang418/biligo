package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func newV2VideoFixture(t *testing.T) (*Server, *database.DB) {
	t.Helper()
	ctx := t.Context()
	s, db := newTestServer(t, "legacy-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,audio_only,meta_json) VALUES
			(1,'favorite','10','Fav','fav',1,0,'{"f_id":10}'),
			(2,'collection','20:30:1','Col','col',1,0,'{"s_id":30,"m_id":20,"collection_type":1}'),
			(3,'bangumi','ss98','Bangumi','bg',1,0,'{"season_id":"98"}'),
			(4,'pugv','ss99','Course','pg',1,1,'{"season_id":"99"}');
		INSERT INTO video(id,bvid,name,source_id,download_status) VALUES
			(1,'BV1','One',1,28672),
			(2,'BV2','Two',1,28672),
			(4,'BV4','Four',3,28672),
			(5,'BV5','Five',4,28672),
			(8,'BV8','Eight',3,28672);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES
			(1,1,1,11,'P1'),
			(2,2,1,12,'P1'),
			(3,4,1,41,'P1'),
			(4,5,1,51,'P1'),
			(5,5,2,52,'P2'),
			(8,8,1,81,'P1');
	`); err != nil {
		t.Fatal(err)
	}
	return s, db
}

func TestLegacyBangumiTitleUsesEpisodeAndCachesLookup(t *testing.T) {
	s, db := newV2VideoFixture(t)
	if _, err := db.SQL.Exec("UPDATE video SET ep_id=CAST(id AS TEXT) WHERE id IN (4,5,8)"); err != nil {
		t.Fatal(err)
	}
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

func TestVideoReadEndpointsWithV2Records(t *testing.T) {
	s, _ := newV2VideoFixture(t)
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
			if err := json.Unmarshal(raw, &result); err != nil || result.Video.ID != 5 || len(result.Pages) != 2 || result.Source == nil || !result.Source.AudioOnly {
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
