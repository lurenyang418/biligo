package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSourceDownloadOptionsPatchUpdatesTheWorkerSettings(t *testing.T) {
	ctx := t.Context()
	s, db := newTestServer(t, "fixture-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO favorite(id,f_id,name,path,enabled,download_danmaku,download_subtitle,download_ai_subtitle)
		VALUES(1,42,'fixture','favorites',1,1,1,1);
		INSERT INTO video(id,bvid,name,favorite_id) VALUES(1,'BV1abcdefgh2','fixture',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'part');
		INSERT INTO video_source(id,name,type) VALUES(1,'episode fixture',1),(2,'course fixture',2);
        INSERT INTO collection(id,s_id,m_id,type,name) VALUES(1,11,22,2,'collection fixture');
        INSERT INTO submission(id,upper_id,upper_name) VALUES(1,22,'submission fixture');
        INSERT INTO watch_later(id) VALUES(1);`); err != nil {
		t.Fatal(err)
	}
	call := func(source, payload, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/video-sources/"+source+"/download-options", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const filter = `{"video_max_quality":"Quality1080p","video_min_quality":"Quality360p","audio_max_quality":"Quality192k","audio_min_quality":"Quality64k",
		"codecs":["AVC"],"no_dolby_video":true,"no_dolby_audio":true,"no_hdr":true,"no_hires":true}`
	for _, tc := range []struct {
		item, payload, token, want string
		code                       int
	}{
		{"favorite/1", `{"audio_only":true}`, "", "", http.StatusUnauthorized},
		{"favorite/1", `{"audio_only":true,"audio_only_m4a_only":true,"flat_folder":true,"ai_subtitle_language":" en "}`, "fixture-token", `"ai_subtitle_language":"en"`, http.StatusOK},
		{"favorite/1", `{"download_cover":false,"download_nfo":false}`, "fixture-token", `"download_nfo":false`, http.StatusOK},
		{"favorite/1", `{"filter_option":` + filter + `}`, "fixture-token", `"codecs":["AVC"]`, http.StatusOK},
		{"favorite/1", `{"audio_only":false,"filter_option":{"codecs":[]}}`, "fixture-token", "", http.StatusBadRequest},
		{"collection/1", `{"collection_aggregate_enabled":true}`, "fixture-token", `"collection_aggregate_enabled":true`, http.StatusOK},
		{"submission/1", `{"use_dynamic_api":true}`, "fixture-token", `"use_dynamic_api":true`, http.StatusOK},
		{"watch_later/1", `{"download_charge_videos":true}`, "fixture-token", `"download_charge_videos":true`, http.StatusOK},

		{"pugv/1", `{"audio_only":true}`, "fixture-token", "", http.StatusNotFound},
		{"pugv/2", `{"audio_only":true}`, "fixture-token", `"source_type":"pugv"`, http.StatusOK},
		{"bangumi/1", `{"download_danmaku":true}`, "fixture-token", `"download_danmaku":true`, http.StatusOK},
	} {
		rec := call(tc.item, tc.payload, tc.token)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s %s: %d %s", tc.item, tc.payload, rec.Code, rec.Body)
		}
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil || !page.AudioOnly || !page.M4AOnly || !page.Flat || page.DownloadDanmaku || page.DownloadSubtitle ||
		!page.DownloadAISubtitle || page.AISubtitleLanguage != "en" || page.Filter == nil {
		t.Fatalf("updated worker settings: %+v (%v)", page, err)
	}
	rec := call("favorite/1", `{"audio_only_m4a_only":false,"filter_option":null}`, "fixture-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"filter_option":null`) ||
		!strings.Contains(rec.Body.String(), `"download_subtitle":true`) {
		t.Fatalf("remove source filter: %d %s", rec.Code, rec.Body)
	}
	page, err = db.DownloadPage(ctx, 1)
	if err != nil || !page.AudioOnly || page.M4AOnly || !page.DownloadDanmaku || !page.DownloadSubtitle ||
		page.DownloadCover || page.DownloadNFO || page.Filter != nil {
		t.Fatalf("retained worker settings: %+v (%v)", page, err)
	}
	sources, err := db.ListVideoSources(ctx)
	if err != nil || len(sources.Bangumi) != 1 || sources.Bangumi[0].AudioOnly || !sources.Bangumi[0].DownloadDanmaku ||
		!sources.Bangumi[0].DownloadCover || !sources.Bangumi[0].DownloadNFO ||
		len(sources.Pugv) != 1 || !sources.Pugv[0].AudioOnly || sources.Pugv[0].DownloadDanmaku {
		t.Fatalf("episode settings were not isolated by type: %+v (%v)", sources, err)
	}
}
