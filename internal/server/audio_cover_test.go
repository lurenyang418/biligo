package server

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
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

func TestAudioDownloadEmbedsCoverBeforePublication(t *testing.T) {
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media tools missing: %v %v", first, second)
		}
		t.Skip("media tools unavailable")
	}
	for _, tc := range []struct {
		name         string
		split        bool
		missingCover bool
		linked       bool
	}{
		{name: "single M4A"}, {name: "chapter M4As", split: true},
		{name: "optional cover failure", missingCover: true}, {name: "recover published inode", linked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, db := newTestServer(t, "fixture-token")
			if err := db.InitializeCatalog(ctx); err != nil {
				t.Fatal(err)
			}
			credential := bilibili.Credential{Sessdata: "fixture-session", BiliJCT: "fixture-csrf", Buvid3: "fixture-device", DedeUserID: "42"}
			if err := db.SaveCredential(ctx, &credential); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL.ExecContext(ctx, `INSERT INTO favorite(id,f_id,name,path,enabled,audio_only,audio_only_m4a_only,split_chapters_after_download)
				VALUES(1,42,'fixture','audio',1,1,1,?);
				INSERT INTO video(id,bvid,name,favorite_id,cover) VALUES(1,'BV1abcdefgh2','fixture',1,'https://i0.hdslb.com/audio-cover.png');
				INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'original')`, tc.split); err != nil {
				t.Fatal(err)
			}
			jobID, err := db.QueuePageDownload(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(s.cfg.MediaDir, "audio", "video-1")
			work := filepath.Join(dir, ".biligo-work", jobID)
			if err := os.MkdirAll(work, 0o700); err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(work, "result-44.m4a")
			cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
				"sine=frequency=440:sample_rate=44100:duration=4", "-c:a", "aac", stage)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate M4A: %v %s", err, out)
			}
			final := filepath.Join(dir, "video-1-P1.m4a")
			if tc.linked {
				if err := os.Link(stage, final); err != nil {
					t.Fatal(err)
				}
			}

			var cover bytes.Buffer
			if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
				t.Fatal(err)
			}
			var covers int
			client := bilibili.New(upstreamFixture(func(r *http.Request) (*http.Response, error) {
				status := http.StatusOK
				var body []byte
				switch r.URL.Path {
				case "/audio-cover.png":
					if r.Header.Get("Cookie") != "" {
						t.Fatal("cover request contained credentials")
					}
					covers++
					body = cover.Bytes()
					if tc.missingCover {
						status = http.StatusServiceUnavailable
					}
				case "/x/web-interface/nav":
					body = []byte(`{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
				case "/x/web-interface/view":
					body = []byte(`{"code":0,"data":{"aid":42,"bvid":"BV1abcdefgh2","pages":[{"cid":44,"page":1,"duration":4}]}}`)
				case "/x/player/wbi/v2":
					body = []byte(`{"code":0,"data":{"view_points":[{"from":0,"to":2,"content":"开头"},{"from":2,"to":4,"content":"后半段"}]}}`)
				default:
					t.Fatalf("unexpected upstream path %s", r.URL.Path)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
			}))
			processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
			job, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
			if err != nil || job == nil {
				t.Fatalf("claim audio task: %v %v", job, err)
			}
			handler := task.FavoriteDownloadHandler(db, client, nil, processor, s.cfg.MediaDir)
			if err := handler(ctx, *job, func(done, total int64) error {
				return db.UpdateTaskProgress(ctx, *job, done, total)
			}); err != nil {
				t.Fatal(err)
			}
			wantCalls := 1
			if tc.linked {
				wantCalls = 0
			}
			if covers != wantCalls {
				t.Fatalf("cover requests = %d, want %d", covers, wantCalls)
			}
			video, err := db.GetVideo(ctx, 1)
			count := 1
			if tc.split {
				count = 2
			}
			if err != nil || len(video.Pages) != count {
				t.Fatalf("audio pages: %+v, %v", video.Pages, err)
			}
			var totalSize int64
			for _, page := range video.Pages {
				if page.Path == nil {
					t.Fatal("audio file path missing")
				}
				info, err := processor.Probe(ctx, filepath.Join(s.cfg.MediaDir, *page.Path))
				wantPicture := !tc.missingCover && !tc.linked
				if err != nil || info.HasAttachedPicture() != wantPicture || info.Streams[0].Codec != "aac" {
					t.Fatalf("unexpected audio media: %+v (%v)", info, err)
				}
				totalSize += info.Size
			}
			var recordedSize int64
			if tc.split {
				err = db.SQL.QueryRowContext(ctx, "SELECT total_file_size_bytes FROM video WHERE id=1").Scan(&recordedSize)
			} else {
				err = db.SQL.QueryRowContext(ctx, "SELECT progress_total FROM task_queue WHERE public_id=?", jobID).Scan(&recordedSize)
			}
			if err != nil || recordedSize != totalSize {
				t.Fatalf("recorded audio size = %d, want %d (%v)", recordedSize, totalSize, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if !strings.HasSuffix(entry.Name(), ".m4a") && entry.Name() != ".biligo-work" {
					t.Fatalf("M4A-only mode left a sidecar: %s", entry.Name())
				}
			}
		})
	}
}
