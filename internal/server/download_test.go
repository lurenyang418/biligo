package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
	"biligo/internal/downloader"
	"biligo/internal/media"
	"biligo/internal/task"
)

func TestFavoriteDownloadThroughWorkerToLocalPlayback(t *testing.T) {
	testDownloadThroughWorkerToLocalPlayback(t, database.FavoriteKind, false, false)
}

func TestBangumiDownloadThroughWorkerToLocalPlayback(t *testing.T) {
	testDownloadThroughWorkerToLocalPlayback(t, database.BangumiKind, false, false)
}

func TestPugvDownloadThroughWorkerToLocalPlayback(t *testing.T) {
	testDownloadThroughWorkerToLocalPlayback(t, database.PugvKind, false, false)
}

func TestBangumiSegmentedDownloadThroughWorkerToLocalPlayback(t *testing.T) {
	testDownloadThroughWorkerToLocalPlayback(t, database.BangumiKind, true, false)
}

func TestDownloadAppliesConfiguredFilename(t *testing.T) {
	testDownloadThroughWorkerToLocalPlayback(t, database.FavoriteKind, false, true)
}

func testDownloadThroughWorkerToLocalPlayback(t *testing.T, kind database.ScanSourceKind, segmented, named bool) {
	t.Helper()
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media tools missing: %v %v", first, second)
		}
		t.Skip("media tools unavailable")
	}
	s, db := newTestServer(t, "secret-token")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if episodeType := kind.EpisodeType(); episodeType != 0 {
		bvid := "BV1abcdefgh2"
		if kind == database.PugvKind {
			bvid = "av3"
		}
		if _, err := db.SQL.Exec(`INSERT INTO video_source(id,name,path,type,enabled,download_subtitle,download_danmaku)
			VALUES(1,'fixture',?,?,1,1,1)`, string(kind), episodeType); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO video(id,bvid,name,source_id,source_type,ep_id,category)
			VALUES(1,?,'fixture episode',1,?,'88',1)`, bvid, episodeType); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'first episode')`); err != nil {
			t.Fatal(err)
		}
		credential := bilibili.Credential{Sessdata: "episode-session", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "42"}
		if err := db.SaveCredential(ctx, &credential); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := db.SQL.Exec(`INSERT INTO favorite(id,f_id,name,path,enabled,download_subtitle,download_danmaku) VALUES(1,42,'fixture','favorites',1,1,1);
		INSERT INTO video(id,bvid,name,favorite_id) VALUES(1,'BV1abcdefgh2','fixture video',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'part one');`); err != nil {
			t.Fatal(err)
		}
	}
	if named {
		if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
			"video_name": json.RawMessage(`"{{title}}"`),
			"page_name":  json.RawMessage(`"P{{pid_pad}}-{{ptitle}}"`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	clips := make(map[string][]byte)
	for _, input := range []struct{ path, source, codec string }{
		{"/video", "testsrc2=size=128x72:rate=10:duration=1", "mpeg4"},
		{"/audio", "sine=frequency=440:sample_rate=44100:duration=1", "aac"},
	} {
		file := filepath.Join(dir, filepath.Base(input.path)+".mp4")
		cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", input.source, "-c", input.codec, file)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate input: %v %s", err, out)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		clips[input.path] = data
	}
	if segmented {
		for _, color := range []string{"red", "blue"} {
			file := filepath.Join(dir, color+".mp4")
			cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error",
				"-f", "lavfi", "-i", "color=c="+color+":size=128x72:rate=10:duration=1",
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
				"-c:v", "mpeg4", "-c:a", "aac", file)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate segment: %v %s", err, out)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			clips["/"+color] = data
		}
	}
	upstream := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/player/wbi/playurl", "/pgc/player/web/playurl", "/pugv/player/web/playurl":
			if r.URL.Query().Get("cid") != "44" {
				t.Error("incorrect page CID")
			}
			shape := "data"
			wantPath := "/x/player/wbi/playurl"
			switch kind {
			case database.BangumiKind:
				shape = "result"
				wantPath = "/pgc/player/web/playurl"
			case database.PugvKind:
				wantPath = "/pugv/player/web/playurl"
				if r.URL.Query().Get("avid") != "3" {
					t.Error("incorrect course AID")
				}
			}
			if r.URL.Path != wantPath {
				t.Errorf("got stream path %s, want %s", r.URL.Path, wantPath)
			}
			if kind.EpisodeType() != 0 {
				cookie, err := r.Cookie("SESSDATA")
				if r.URL.Query().Get("ep_id") != "88" || err != nil || cookie.Value != "episode-session" {
					t.Error("incorrect episode stream request")
				}
			}
			body = `{"code":0,"` + shape + `":{"dash":{"video":[{"id":80,"codecid":7,"baseUrl":"https://fixture.bilivideo.com/video"}],
                "audio":[{"id":30280,"baseUrl":"https://fixture.bilivideo.com/audio"}]}}}`
			if segmented {
				body = `{"code":0,"` + shape + `":{"durl":[{"url":"https://fixture.bilivideo.com/red"},
					{"url":"https://fixture.bilivideo.com/blue"}]}}`
			}
		case "/x/web-interface/view":
			body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2"}}`
		case "/x/player/wbi/v2":
			body = `{"code":0,"data":{"subtitle":{"subtitles":[]}}}`
		default:
			t.Errorf("unexpected Bilibili endpoint %s", r.URL.Path)
			body = `{"code":-404}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	httpClient := task.MediaCDNClient()
	continueAudio := make(chan struct{})
	httpClient.Transport = upstreamFixture(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Error("account cookie leaked to CDN")
		}
		content := clips[r.URL.Path]
		if named && r.URL.Path == "/audio" {
			if r.Header.Get("Range") != "" {
				// Use a single-stream transfer so the test can pause halfway through the body.
				return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(content)),
					Body: io.NopCloser(bytes.NewReader(content))}, nil
			}
			reader, writer := io.Pipe()
			go func() {
				defer writer.Close()
				delay := time.NewTimer(650 * time.Millisecond)
				defer delay.Stop()
				select {
				case <-r.Context().Done():
					return
				case <-delay.C:
				}
				if _, err := writer.Write(content[:len(content)/2]); err != nil {
					return
				}
				select {
				case <-r.Context().Done():
				case <-continueAudio:
					_, _ = writer.Write(content[len(content)/2:])
				}
			}()
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(content)), Body: reader}, nil
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"asset-fixture"`)
		http.ServeContent(rec, r, "component.mp4", time.Time{}, bytes.NewReader(content))
		return rec.Result(), nil
	})
	processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	handler := task.FavoriteDownloadHandler(db, upstream, downloader.New(s.cfg.MediaDir, downloader.Options{Client: httpClient, ChunkSize: 4096}), processor, s.cfg.MediaDir)
	req := httptest.NewRequest("POST", "/api/pages/1/download", nil)
	req.Header.Set("Authorization", "secret-token")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("enqueue: %d %s", rec.Code, rec.Body)
	}
	var response struct {
		Data struct {
			ID string `json:"task_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || response.Data.ID == "" {
		t.Fatalf("missing task ID: %s (%v)", rec.Body, err)
	}
	readState := func(want string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/downloads/tasks/"+response.Data.ID, nil)
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"`+want+`"`) {
			t.Fatalf("task status = %d %s, want %s", rec.Code, rec.Body, want)
		}
	}
	readState(database.TaskPending)
	done := make(chan struct{})
	worker := task.NewWorker(db, slog.Default(), map[string]task.Handler{database.DownloadFavoritePageTask: handler}, task.Options{PollInterval: 10 * time.Millisecond})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	if named {
		var item database.ActiveDownload
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			req := httptest.NewRequest("GET", "/api/downloads/progress", nil)
			req.Header.Set("Authorization", "secret-token")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			var response struct {
				Data []database.ActiveDownload `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("download progress: %d %s (%v)", rec.Code, rec.Body, err)
			}
			if len(response.Data) == 1 && response.Data[0].Phase == "下载音频流" && response.Data[0].Speed > 0 {
				item = response.Data[0]
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		audioSize, videoSize := len(clips["/audio"]), len(clips["/video"])
		if item.ID != "bilibili:1:1" || item.FileName != "P01-part one.mp4" || item.StartedAt == "" ||
			item.Done != int64(videoSize+audioSize/2) || item.Total != int64(videoSize+audioSize) ||
			item.ETA == nil || *item.ETA != (item.Total-item.Done-1)/item.Speed+1 {
			t.Fatalf("active DASH transfer snapshot: %+v", item)
		}
		close(continueAudio)
	}
	var status string
	var lastError string
	var attempts int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := db.SQL.QueryRow("SELECT status,last_error,attempts FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&status, &lastError, &attempts); err != nil {
			t.Fatal(err)
		}
		if status == database.TaskCompleted || status == database.TaskFailed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status != database.TaskCompleted || attempts != 1 {
		t.Fatalf("download worker status %s after %d attempts: %s", status, attempts, lastError)
	}
	readState(database.TaskCompleted)
	recent, err := db.Ingests(ctx, true, 10)
	if err != nil || len(recent) != 1 || recent[0].Speed == nil || *recent[0].Speed == 0 {
		t.Fatalf("download average missing from recent activity: %+v (%v)", recent, err)
	}
	var path string
	var mediaStatus uint32
	if err := db.SQL.QueryRow("SELECT path,download_status FROM page WHERE id=1").Scan(&path, &mediaStatus); err != nil || mediaStatus&(56|7<<12) != 56|7<<12 {
		t.Fatalf("page state = %d, error: %v", mediaStatus, err)
	}
	if named && path != filepath.Join("favorites", "fixture video", "P01-part one.mp4") {
		t.Fatalf("configured filename not applied: %q", path)
	}
	if kind == database.BangumiKind {
		showDir := filepath.Join(s.cfg.MediaDir, "bangumi", "fixture")
		seasonDir := filepath.Join(showDir, "Season 01")
		for file, fragments := range map[string][]string{
			filepath.Join(showDir, "tvshow.nfo"):                       {"<tvshow>", "<title>fixture</title>"},
			filepath.Join(seasonDir, "season.nfo"):                     {"<season>", "<seasonnumber>1</seasonnumber>"},
			filepath.Join(seasonDir, "fixture S01E01 - first episode.nfo"): {"<episodedetails>", "<showtitle>fixture</showtitle>", ">ep88</uniqueid>"},
		} {
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range fragments {
				if !strings.Contains(string(content), fragment) {
					t.Fatalf("%s missing %q", file, fragment)
				}
			}
		}
	}
	var danmakuTasks int
	if err := db.SQL.QueryRow("SELECT count(*) FROM task_queue WHERE task_type=? AND status='pending'", database.RefreshDanmakuTask).Scan(&danmakuTasks); err != nil || danmakuTasks != 1 {
		t.Fatalf("new download did not queue danmaku: %d (%v)", danmakuTasks, err)
	}

	result, err := processor.Probe(ctx, filepath.Join(s.cfg.MediaDir, path))
	if err != nil || len(result.Streams) != 2 {
		t.Fatalf("expected merged tracks: %+v %v", result, err)
	}
	if segmented && result.Duration < 1900*time.Millisecond {
		t.Fatalf("expected both segments in output, got duration %v", result.Duration)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/videos/stream/1", nil)
	req.Header.Set("Range", "bytes=0-11")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 206 || !bytes.Contains(rec.Body.Bytes(), []byte("ftyp")) {
		t.Fatalf("local playback failed: %d %s", rec.Code, rec.Body)
	}
}

func TestSubtitleRetryKeepsExistingMedia(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx := context.Background()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCredential(ctx, &bilibili.Credential{
		Sessdata: "fixture-session", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "3",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO favorite(id,f_id,name,path,enabled,download_subtitle,download_ai_subtitle,ai_subtitle_language)
		VALUES(1,42,'fixture','favorites',1,1,1,'zh-CN+en');
		INSERT INTO video(id,bvid,name,favorite_id) VALUES(1,'BV1abcdefgh2','fixture video',1);
		INSERT INTO page(id,video_id,pid,cid,name,path,download_status) VALUES(1,1,1,44,'part one','media.mp4',56);`); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(s.cfg.MediaDir, "media.mp4")
	if err := os.WriteFile(mediaPath, []byte("already downloaded"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cfg.MediaDir, "media.nfo"), []byte("<movie><title>curated</title></movie>"), 0o640); err != nil {
		t.Fatal(err)
	}
	enCalls := 0
	upstream := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
		body, status := "", http.StatusOK
		switch r.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/web-interface/view":
			body = `{"code":0,"data":{"aid":3,"bvid":"BV1abcdefgh2"}}`
		case "/x/player/wbi/v2":
			q := r.URL.Query()
			if q.Get("aid") != "3" || q.Get("cid") != "44" || q.Get("w_rid") == "" || !strings.Contains(r.Header.Get("Cookie"), "SESSDATA=fixture-session") {
				t.Errorf("unexpected subtitle metadata request: %s", r.URL.Path)
			}
			body = `{"code":0,"data":{"subtitle":{"subtitles":[
				{"lan":"zh-CN","subtitle_url":"//aisubtitle.hdslb.com/bfs/subtitle/zh"},
				{"lan":"ai-zh","subtitle_url":"//aisubtitle.hdslb.com/bfs/ai_subtitle/duplicate"},
				{"lan":"ai-en","subtitle_url":"//aisubtitle.hdslb.com/bfs/ai_subtitle/en"},
				{"lan":"ja","subtitle_url":"https://example.com/unsafe"},
				{"lan":"../../escape","subtitle_url":"//aisubtitle.hdslb.com/unsafe"}
			]}}}`
		case "/bfs/subtitle/zh", "/bfs/ai_subtitle/en":
			if r.Header.Get("Cookie") != "" {
				t.Error("subtitle CDN received account cookies")
			}
			if r.URL.Path == "/bfs/subtitle/zh" {
				body = `{"body":[{"from":0.555,"to":1.75,"content":"<b>你好</b>"}]}`
			} else {
				enCalls++
				body = `{"body":[{"from":0.6,"to":1.7,"content":"Hello! &amp; welcome."}]}`
				if enCalls == 1 {
					status = http.StatusServiceUnavailable
				}
			}
		default:
			t.Errorf("unexpected endpoint: %s", r.URL.Path)
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	handler := task.FavoriteDownloadHandler(db, upstream, nil, nil, s.cfg.MediaDir)
	req := httptest.NewRequest("POST", "/api/pages/1/download", nil)
	req.Header.Set("Authorization", "secret-token")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue subtitle retry: %d %s", rec.Code, rec.Body)
	}
	for i, expected := range []uint32{56 | 7 | 7<<6 | 1<<12, 56 | 7 | 7<<6 | 7<<12} {
		job, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim attempt %d: %+v %v", i+1, job, err)
		}
		result := handler(ctx, *job, func(done, total int64) error { return db.UpdateTaskProgress(ctx, *job, done, total) })
		if (result == nil) != (i == 1) {
			t.Fatalf("subtitle attempt %d: %v", i+1, result)
		}
		if err := db.FinishTask(ctx, *job, result == nil, false, "", 0); err != nil {
			t.Fatal(err)
		}
		var status uint32
		if err := db.SQL.QueryRow("SELECT download_status FROM page WHERE id=1").Scan(&status); err != nil || status != expected {
			t.Fatalf("page status = %d, want %d: %v", status, expected, err)
		}
	}
	for name, want := range map[string]string{
		"media.nfo":          "<movie><title>curated</title></movie>",
		"media.mp4":          "already downloaded",
		"media.zh-CN.srt":    "1\n00:00:00,555 --> 00:00:01,750\n你好\n\n",
		"media.ai-en.srt":    "1\n00:00:00,600 --> 00:00:01,700\nHello! & welcome.\n\n",
		"media.zh-CN-en.srt": "1\n00:00:00,555 --> 00:00:01,750\nHello! & welcome.\n你好\n\n",
	} {
		got, err := os.ReadFile(filepath.Join(s.cfg.MediaDir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q (%v)", name, got, err)
		}
	}
}

func TestInterruptedDownloadReusesTaskAndPublishedFile(t *testing.T) {
	ctx := t.Context()
	s, db := newTestServer(t, "secret-token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO favorite(id,f_id,name,path,enabled) VALUES(1,42,'fixture','favorites',1);
		INSERT INTO video(id,bvid,name,favorite_id) VALUES(1,'BV1abcdefgh2','fixture',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'part one');`); err != nil {
		t.Fatal(err)
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "secret-token")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	queueDownload := func() string {
		t.Helper()
		rec := call("POST", "/api/pages/1/download")
		var response struct {
			Data struct {
				ID string `json:"task_id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || response.Data.ID == "" {
			t.Fatalf("enqueue download: %d %s (%v)", rec.Code, rec.Body, err)
		}
		return response.Data.ID
	}
	claim := func() database.Task {
		t.Helper()
		job, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim download: %+v (%v)", job, err)
		}
		return *job
	}
	id := queueDownload()
	first := claim()
	if rec := call("DELETE", "/api/queue/tasks/"+id); rec.Code != http.StatusOK {
		t.Fatalf("cancel running task: %d %s", rec.Code, rec.Body)
	}
	if err := db.UpdateTaskProgress(ctx, first, 1, 1); !errors.Is(err, database.ErrLeaseLost) {
		t.Fatalf("cancelled job could still report completion: %v", err)
	}
	if err := db.UpdateDownloadProgress(ctx, first, database.DownloadTransferProgress{Done: 1, Total: 2}); !errors.Is(err, database.ErrLeaseLost) {
		t.Fatalf("cancelled download could still report transfer progress: %v", err)
	}
	if err := db.FinishTask(ctx, first, false, true, "", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if got := queueDownload(); got != id {
			t.Fatalf("cancelled download changed task ID: %s, want %s", got, id)
		}
	}
	for i := 1; i <= 3; i++ {
		job := claim()
		if job.ID != id || job.Attempts != i {
			t.Fatalf("unexpected attempted task: %+v", job)
		}
		if err := db.FinishTask(ctx, job, false, false, "fixture failure", 0); err != nil {
			t.Fatal(err)
		}
	}
	state, err := db.PageDownloadState(ctx, id)
	if err != nil || state.State != database.TaskFailed {
		t.Fatalf("expected exhausted retries: %+v (%v)", state, err)
	}
	destination := filepath.Join(s.cfg.MediaDir, "favorites", "fixture", "fixture.mp4")
	stage := filepath.Join(filepath.Dir(destination), ".biligo-work", id, "result.mp4")
	if err := os.MkdirAll(filepath.Dir(stage), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, []byte("prepared media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(stage), "44-video-80-7-0.bin"), []byte("original component"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(stage, destination); err != nil {
		t.Fatal(err)
	}
	if got := queueDownload(); got != id {
		t.Fatalf("failed download changed task ID: %s, want %s", got, id)
	}
	retried := claim()
	if retried.ID != id || retried.Attempts != 1 || retried.Lease == first.Lease {
		t.Fatalf("unexpected retried task: %+v", retried)
	}
	handler := task.FavoriteDownloadHandler(db, nil, nil, nil, s.cfg.MediaDir)
	if err := handler(ctx, retried, func(done, total int64) error {
		return db.UpdateTaskProgress(ctx, retried, done, total)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, retried, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil || page.Path == nil || filepath.Join(s.cfg.MediaDir, *page.Path) != destination || page.Status&56 != 56 {
		t.Fatalf("rebuilt download record: %+v (%v)", page, err)
	}
	if raw, err := os.ReadFile(destination); err != nil || string(raw) != "prepared media" {
		t.Fatalf("published file changed: %q (%v)", raw, err)
	}
}
