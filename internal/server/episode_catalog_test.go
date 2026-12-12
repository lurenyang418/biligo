package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/bilibili"
)

func TestEpisodeDiscoveryLoadsSeasonsAndCoursePages(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	if err := db.InitializeCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES
		(1,'bangumi','101','selected','one',1,'{"season_id":"101","download_all_seasons":false,"selected_seasons":["101","102"]}'),
		(2,'bangumi','103','all','two',1,'{"season_id":"103","download_all_seasons":true,"selected_seasons":["103"]}'),
		(3,'bangumi','104','disabled','three',0,'{"season_id":"104","download_all_seasons":false}'),
		(4,'pugv','105','course','four',1,'{"season_id":"105"}')`); err != nil {
		t.Fatal(err)
	}
	currentFetches, courseFetches := 0, 0
	s.bili = bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Error("expected anonymous catalog requests")
		}
		var body string
		status := http.StatusOK
		q := r.URL.Query()
		switch r.URL.Path {
		case "/pgc/view/web/season":
			switch q.Get("season_id") {
			case "101":
				currentFetches++
				body = `{"code":0,"result":{"season_id":101,"title":"First full","season_title":"Season One","evaluate":"summary","episodes":[{}],"seasons":[
					{"season_id":"101"},{"season_id":102,"season_title":"Season Two","cover":"fallback"},
					{"season_id":103,"season_title":"Season Three"},{"season_id":102}]}}`
			case "102":
				body = `{"code":0,"result":{"season_id":"102","media_id":772,"title":"Second full","episodes":[{},{}]}}`
			case "103":
				body = `{"code":-404}`
			default:
				t.Errorf("unexpected season ID: %v", q)
			}
		case "/pugv/app/web/season/page":
			courseFetches++
			if q.Get("mid") != "9007199254740995" || q.Get("ps") != "30" {
				t.Errorf("bad course query: %v", q)
			}
			switch q.Get("pn") {
			case "1":
				body = `{"code":0,"data":{"items":[{"season_id":205,"title":"course one","ep_count":12}],"page":{"next":true}}}`
			case "2":
				body = `{"code":0,"data":{"items":[{"season_id":205,"title":"duplicate"},{"season_id":"206","title":"course two","status":"updated"}],"page":{"next":false}}}`
			}
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	}))
	for _, tc := range []struct {
		path   string
		code   int
		want   []string
		absent string
	}{
		{"/api/bangumi/seasons/101", 200, []string{`"season_id":"101"`, `"full_title":"First full"`, `"media_id":"772"`, `"episode_count":2`, `"season_title":"Season Three"`}, ""},
		{"/api/bangumi/seasons/invalid", 400, nil, ""},
		{"/api/pugv/up-courses?up_id=9007199254740995", 200, []string{`"up_id":"9007199254740995"`, `"season_id":"206"`, `"episode_count":12`}, "duplicate"},
		{"/api/video-sources/bangumi/list", 200, []string{`"total_count":2`, `"selected_seasons_count":2`, `"download_all_seasons":true`}, "disabled"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "fixture-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.code || tc.absent != "" && strings.Contains(rec.Body.String(), tc.absent) {
			t.Fatalf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
		for _, expected := range tc.want {
			if !strings.Contains(rec.Body.String(), expected) {
				t.Fatalf("%s: missing %s in %s", tc.path, expected, rec.Body)
			}
		}
	}
	if currentFetches != 1 || courseFetches != 2 {
		t.Fatalf("unexpected number of catalog requests: season=%d courses=%d", currentFetches, courseFetches)
	}
}
