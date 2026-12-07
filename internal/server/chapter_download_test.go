package server

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/media"
	"biligo/internal/task"
)

func TestChapterDownloadSplitsTheFileAndRebasesSidecars(t *testing.T) {
	t.Run("source filename", func(t *testing.T) { testChapterDownload(t, false) })
	t.Run("season layout", func(t *testing.T) { testChapterDownload(t, true) })
}

func testChapterDownload(t *testing.T, season bool) {
	t.Helper()
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media tools missing: %v %v", first, second)
		}
		t.Skip("media tools unavailable")
	}
	ctx := t.Context()
	s, db := newTestServer(t, "fixture-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if season {
		if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
			"multi_page_use_season_structure": json.RawMessage("true"),
			"multi_page_name":                 json.RawMessage(`"S{{season_pad}}E{{pid_pad}} - {{ptitle}}"`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveCredential(ctx, &bilibili.Credential{
		Sessdata: "fixture-session", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "42",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := db.SQL.Exec(`INSERT INTO favorite(id,f_id,name,path,enabled,split_chapters_after_download,download_subtitle,download_danmaku)
		VALUES(1,42,'fixture','favorites',1,1,1,1);
		INSERT INTO video(id,bvid,name,favorite_id,cover,intro,pubtime,upper_name)
        VALUES(1,'BV1abcdefgh2','fixture & video',1,'//i0.hdslb.com/cover.png','description & details','2025-11-01 12:00:00','fixture author');
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'original');`); err != nil {
		t.Fatal(err)
	}
	id, err := db.QueuePageDownload(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.cfg.MediaDir, "favorites", "fixture & video")
	clipDir := dir
	names := []string{"fixture & video-C01", "fixture & video-C02"}
	if season {
		clipDir = filepath.Join(dir, "Season 01")
		names = []string{"S01E01 - 开头", "S01E02 - 后半段"}
		if err := os.MkdirAll(clipDir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	work := filepath.Join(dir, ".biligo-work", id)
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(work, "result-44.mp4")
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
		"testsrc2=size=128x72:rate=10:duration=4", "-c:v", "mpeg4", "-g", "10", stage)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate chapter input: %v %s", err, out)
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	coverRequests := 0

	upstream := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		var body []byte
		contentType := "application/json"
		switch r.URL.Path {
		case "/x/web-interface/nav":
			body = []byte(`{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
		case "/x/web-interface/view":
			body = []byte(`{"code":0,"data":{"aid":42,"bvid":"BV1abcdefgh2","pages":[{"cid":44,"page":1,"duration":4}]}}`)
		case "/x/player/wbi/v2":
			body = []byte(`{"code":0,"data":{"view_points":[{"from":0,"to":2,"content":"开头"},{"from":2,"to":4,"content":"后半段"}],
				"subtitle":{"subtitles":[{"lan":"en","subtitle_url":"//aisubtitle.hdslb.com/fixture"}]}}}`)
		case "/cover.png":
			if r.Header.Get("Cookie") != "" {
				t.Error("cover request forwarded account credentials")
			}
			coverRequests++
			contentType = "image/png"
			body = cover.Bytes()
		case "/fixture":
			body = []byte(`{"body":[{"from":1.5,"to":2.5,"content":"Across the boundary"},{"from":2.6,"to":3.1,"content":"Second chapter only"}]}`)
		case "/x/v2/dm/web/seg.so":
			contentType = "application/octet-stream"
			body = append(danmakuPacket(12, 1500, "first"), danmakuPacket(13, 2600, "second")...)
		default:
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}))
	processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	run := func(kind string, handler task.Handler) error {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{kind}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim %s: %+v (%v)", kind, job, err)
		}
		err = handler(ctx, *job, func(done, total int64) error {
			return db.UpdateTaskProgress(ctx, *job, done, total)
		})
		if finishErr := db.FinishTask(ctx, *job, err == nil, false, "", 0); finishErr != nil {
			t.Fatal(finishErr)
		}
		return err
	}
	handler := task.FavoriteDownloadHandler(db, upstream, nil, processor, s.cfg.MediaDir)
	collision := filepath.Join(clipDir, names[1]+".mp4")
	if err := os.WriteFile(collision, []byte("unrelated file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(database.DownloadFavoritePageTask, handler); err == nil {
		t.Fatal("chapter publish accepted an unrelated existing file")
	}
	if clip, err := os.Stat(filepath.Join(clipDir, names[0]+".mp4")); !os.IsNotExist(err) {
		t.Fatalf("first chapter published before detecting conflict: %v (%v)", clip, err)
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil || page.Path != nil {
		t.Fatalf("uncommitted chapter changed the source page: %+v (%v)", page, err)
	}
	if err := os.Remove(collision); err != nil {
		t.Fatal(err)
	}
	if season {
		// Keep the recorded output plan across a settings change during recovery.
		if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
			"multi_page_use_season_structure": json.RawMessage("false"),
			"multi_page_name":                 json.RawMessage(`"changed-{{pid}}"`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(database.DownloadFavoritePageTask, handler); err != nil {
		t.Fatal(err)
	}
	video, err := db.GetVideo(ctx, 1)
	if err != nil || len(video.Pages) != 2 || video.Pages[0].Name != "开头" || video.Pages[1].Name != "后半段" {
		t.Fatalf("chapter records: %+v (%v)", video, err)
	}
	for _, part := range video.Pages {
		if part.Path == nil {
			t.Fatalf("chapter has no local media: %+v", part)
		}
		info, err := processor.Probe(ctx, filepath.Join(s.cfg.MediaDir, *part.Path))
		if err != nil || info.Duration < 1800*time.Millisecond || info.Duration > 2200*time.Millisecond {
			t.Fatalf("unexpected chapter clip: %+v (%v)", info, err)
		}
		if err := run(database.RefreshDanmakuTask, task.DanmakuHandler(db, upstream, s.cfg.MediaDir)); err != nil {
			t.Fatal(err)
		}
	}
	if coverRequests != 1 {
		t.Fatalf("chapter covers fetched %d times", coverRequests)
	}
	for i, name := range names {
		raw, err := os.ReadFile(filepath.Join(clipDir, name+".nfo"))
		if err != nil {
			t.Fatal(err)
		}
		var nfo struct {
			XMLName   xml.Name
			Title     string `xml:"title"`
			Plot      string `xml:"plot"`
			Thumb     string `xml:"thumb"`
			UniqueID  string `xml:"uniqueid"`
			Premiered string `xml:"premiered"`
			Season    int    `xml:"season"`
			Episode   int    `xml:"episode"`
			ShowTitle string `xml:"showtitle"`
		}
		if err := xml.Unmarshal(raw, &nfo); err != nil || nfo.UniqueID != fmt.Sprintf("BV1abcdefgh2-chapter-%02d", i+1) ||
			nfo.Title != video.Pages[i].Name || nfo.Plot != "description & details" || nfo.Premiered != "2025-11-01" ||
			nfo.Thumb != name+"-poster.png" {
			t.Fatalf("chapter NFO: %+v (%v)", nfo, err)
		}
		if season && (nfo.XMLName.Local != "episodedetails" || nfo.Season != 1 || nfo.Episode != i+1 || nfo.ShowTitle != "fixture & video") {
			t.Fatalf("chapter episode metadata: %+v", nfo)
		}
		if !season && nfo.XMLName.Local != "movie" {
			t.Fatalf("ordinary chapter should retain its movie metadata: %+v", nfo)
		}
		savedImage, err := os.ReadFile(filepath.Join(clipDir, nfo.Thumb))
		if err != nil || !bytes.Equal(savedImage, cover.Bytes()) {
			t.Fatalf("chapter poster: %v", err)
		}
	}
	if season {
		for path, want := range map[string]string{
			filepath.Join(dir, "tvshow.nfo"):     "<title>fixture &amp; video</title>",
			filepath.Join(clipDir, "season.nfo"): "<seasonnumber>1</seasonnumber>",
		} {
			if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), want) {
				t.Fatalf("directory metadata %s missing %q: %s (%v)", path, want, raw, err)
			}
		}
	}
	coverRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(coverRec, httptest.NewRequest("GET", "/api/videos/1/cover", nil))
	if coverRec.Code != http.StatusOK || coverRec.Header().Get("Content-Type") != "image/png" ||
		!bytes.Equal(coverRec.Body.Bytes(), cover.Bytes()) {
		t.Fatalf("video cover API did not serve the local chapter poster: %d", coverRec.Code)
	}

	firstSubtitle, err := os.ReadFile(filepath.Join(clipDir, names[0]+".en.srt"))
	if err != nil || !strings.Contains(string(firstSubtitle), "00:00:01,500 --> 00:00:02,000") ||
		strings.Contains(string(firstSubtitle), "Second chapter only") {
		t.Fatalf("first subtitle: %s (%v)", firstSubtitle, err)
	}
	secondSubtitle, err := os.ReadFile(filepath.Join(clipDir, names[1]+".en.srt"))
	if err != nil || !strings.Contains(string(secondSubtitle), "00:00:00,000 --> 00:00:00,500") ||
		!strings.Contains(string(secondSubtitle), "00:00:00,600 --> 00:00:01,100") {
		t.Fatalf("second subtitle: %s (%v)", secondSubtitle, err)
	}
	secondDanmaku, err := os.ReadFile(filepath.Join(clipDir, names[1]+".zh-CN.default.ass"))
	if err != nil || !strings.Contains(string(secondDanmaku), "0:00:00.60") || strings.Contains(string(secondDanmaku), "bsync-dm|12|") {
		t.Fatalf("second danmaku: %s (%v)", secondDanmaku, err)
	}
	req := httptest.NewRequest("GET", "/api/videos/stream/2", nil)
	req.Header.Set("Range", "bytes=0-11")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || !bytes.Contains(rec.Body.Bytes(), []byte("ftyp")) {
		t.Fatalf("chapter playback: %d %s", rec.Code, rec.Body)
	}
}
