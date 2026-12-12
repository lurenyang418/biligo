package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/task"
	"google.golang.org/protobuf/encoding/protowire"
)

func danmakuPacket(id uint64, progress uint64, text string) []byte {
	var item []byte
	for _, field := range []struct {
		tag   protowire.Number
		value uint64
	}{{1, id}, {2, progress}, {3, 1}, {5, 0x12ab34}, {8, 1770000000}} {
		item = protowire.AppendVarint(protowire.AppendTag(item, field.tag, protowire.VarintType), field.value)
	}
	item = protowire.AppendString(protowire.AppendTag(item, 7, protowire.BytesType), text)
	return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), item)
}

func TestDanmakuRefreshRetriesAndPreservesLegacyFile(t *testing.T) {
	ctx := context.Background()
	s, db := newTestServer(t, "secret-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','42','fixture','.',1,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,source_id) VALUES(1,'BV1abcdefgh2','fixture video',1);
		INSERT INTO page(id,video_id,pid,cid,name,path,download_status) VALUES(1,1,1,44,'part one','media.mp4',56);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(2,1,2,45,'not downloaded');`); err != nil {
		t.Fatal(err)
	}
	const old = "[Script Info]\nPlayResX: 1280\nPlayResY: 720\n[Events]\n" +
		"Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 2,0:00:01.00,0:00:09.00,Float,bsync-dm|12|1770000000,0,0,0,,old comment\n"
	assPath := filepath.Join(s.cfg.MediaDir, "media.zh-CN.default.ass")
	for name, contents := range map[string]string{"media.mp4": "existing media", assPath: old} {
		if !filepath.IsAbs(name) {
			name = filepath.Join(s.cfg.MediaDir, name)
		}
		if err := os.WriteFile(name, []byte(contents), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	updateStyle := httptest.NewRequest("PUT", "/api/config", strings.NewReader(`{
		"danmaku_font":"Fixture Sans","danmaku_font_size":32,"danmaku_bold":false,"danmaku_outline":2,
		"danmaku_duration":6.5,"danmaku_opacity":100,"danmaku_time_offset":0.5}`))
	updateStyle.Header.Set("Authorization", "secret-token")
	updateStyle.Header.Set("Content-Type", "application/json")
	styleResponse := httptest.NewRecorder()
	s.Handler().ServeHTTP(styleResponse, updateStyle)
	if styleResponse.Code != http.StatusOK {
		t.Fatalf("save layout: %d %s", styleResponse.Code, styleResponse.Body)
	}
	segmentTwo := 0
	freshCID := 44
	client := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body []byte
		var contentType string
		status := http.StatusOK
		switch r.URL.Path {
		case "/x/web-interface/view":
			body = []byte(fmt.Sprintf(`{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2","pages":[{"cid":%d,"page":1,"duration":361}]}}`, freshCID))
			contentType = "application/json"
		case "/x/v2/dm/web/seg.so":
			q := r.URL.Query()
			if q.Get("pid") != "3" || q.Get("oid") != fmt.Sprint(freshCID) || q.Get("type") != "1" {
				t.Errorf("unexpected segment query: %v", q)
			}
			contentType = "application/octet-stream"
			switch q.Get("segment_index") {
			case "1":
				body = danmakuPacket(12, 1000, "upstream duplicate")
			case "2":
				segmentTwo++
				if segmentTwo == 1 {
					status = http.StatusServiceUnavailable
				} else {
					body = danmakuPacket(14, 360321, "new {raw}\\text")
				}
			default:
				t.Error("wrong segment index")
			}
		default:
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}))
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, route := range []string{"/api/videos/1/refresh-danmaku", "/api/pages/1/refresh-danmaku"} {
		if rec := call("POST", route); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"refreshed_pages":1`) {
			t.Fatalf("queue: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := call("POST", "/api/pages/2/refresh-danmaku"); rec.Code != 404 {
		t.Fatalf("queued an unavailable page: %d %s", rec.Code, rec.Body)
	}
	var active int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='pending'", database.RefreshDanmakuTask).Scan(&active); err != nil || active != 1 {
		t.Fatalf("did not deduplicate page/video refresh: %d (%v)", active, err)
	}
	handler := task.DanmakuHandler(db, client, s.cfg.MediaDir)
	for attempt := 1; attempt <= 4; attempt++ {
		job, err := db.ClaimTask(ctx, []string{database.RefreshDanmakuTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim attempt %d: %+v (%v)", attempt, job, err)
		}
		result := handler(ctx, *job, func(done, total int64) error { return db.UpdateTaskProgress(ctx, *job, done, total) })
		if (result == nil) != (attempt > 1) {
			t.Fatalf("attempt %d: %v", attempt, result)
		}
		if attempt == 2 {
			// The page is committed while the worker still owns the queue entry.
			if rec := call("POST", "/api/pages/1/refresh-danmaku"); rec.Code != 200 {
				t.Fatalf("queue overlapping refresh: %d %s", rec.Code, rec.Body)
			}
		}
		if err := db.FinishTask(ctx, *job, result == nil, false, "", 0); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(assPath)
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 1 {
			if string(data) != old {
				t.Fatalf("a partial fetch overwrote the ASS: %q", data)
			}
			continue
		}
		var status, originalCID, snapshotCID, count int
		var lastSync string
		if err := db.SQL.QueryRow(`SELECT download_status,cid,danmaku_cid_snapshot,danmaku_last_write_count,danmaku_last_synced_at
			FROM page WHERE id=1`).Scan(&status, &originalCID, &snapshotCID, &count, &lastSync); err != nil ||
			status != 56|7<<9 || originalCID != 44 || snapshotCID != freshCID || lastSync == "" {
			t.Fatalf("unexpected page sync fields: status=%d cid=%d snapshot=%d count=%d date=%q (%v)", status, originalCID, snapshotCID, count, lastSync, err)
		}
		if !strings.Contains(string(data), "new ｛raw｝＼text") || strings.Count(string(data), "bsync-dm|14|") != 1 {
			t.Fatalf("ASS rendering or deduplication failed: %q", data)
		}
		if !strings.Contains(string(data), `0:06:00.82,0:06:07.32,Float,bsync-dm|14|`) ||
			!strings.Contains(string(data), `\fnFixture Sans\fs32\b0\bord2.00\alpha&H64&`) {
			t.Fatalf("configured ASS timing or styling missing: %s", data)
		}
		switch attempt {
		case 2, 3:
			if !strings.HasPrefix(string(data), old) || count != 3-attempt {
				t.Fatalf("failed to keep original file or append new data: count=%d\n%s", count, data)
			}
			if attempt == 3 {
				freshCID = 46
			}
			if rec := call("POST", "/api/pages/1/refresh-danmaku"); rec.Code != 200 {
				t.Fatalf("queue subsequent refresh: %d %s", rec.Code, rec.Body)
			}
		case 4:
			if strings.Contains(string(data), "old comment") || count != 2 {
				t.Fatalf("CID change did not rebuild the ASS: count=%d\n%s", count, data)
			}
		}
	}
}
