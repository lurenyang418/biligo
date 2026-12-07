package server

import (
	"encoding/json"
	"fmt"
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

func TestGroupedChaptersReserveEpisodeNumbersBeforeOutOfOrderDownload(t *testing.T) {
	t.Run("collection", func(t *testing.T) { testGroupedChapters(t, false) })
	t.Run("submission", func(t *testing.T) { testGroupedChapters(t, true) })
}

func testGroupedChapters(t *testing.T, submission bool) {
	t.Helper()
	ffmpeg, ffmpegErr := exec.LookPath("ffmpeg")
	ffprobe, ffprobeErr := exec.LookPath("ffprobe")
	if ffmpegErr != nil || ffprobeErr != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media tools missing: %v %v", ffmpegErr, ffprobeErr)
		}
		t.Skip("media tools unavailable")
	}
	ctx := t.Context()
	s, db := newTestServer(t, "token")
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	options := map[string]json.RawMessage{
		"collection_unified_name": json.RawMessage(`"S{{season_pad}}E{{episode_pad}}"`),
	}
	if submission {
		options["collection_folder_mode"] = json.RawMessage(`"up_seasonal"`)
	}
	if _, err := db.SaveSettings(ctx, options); err != nil {
		t.Fatal(err)
	}
	catalog := `INSERT INTO collection(id,m_id,s_id,type,name,path,enabled,aggregate_enabled,aggregate_season_number,split_chapters_after_download)
		VALUES(1,42,123,2,'Season name','library',1,1,2,1);
		INSERT INTO video(id,bvid,name,upper_name,collection_id,episode_number) VALUES
			(1,'BV1abcdefgh2','Earlier','Uploader',1,1),(2,'BV1abcdefgh3','Later','Uploader',1,2);`
	if submission {
		catalog = `INSERT INTO submission(id,upper_id,upper_name,path,enabled,split_chapters_after_download) VALUES(1,42,'Uploader','library',1,1);
			INSERT INTO biligo_submission_seasons(submission_id,season_key,season_number,title) VALUES(1,'123',2,'Season name');
			INSERT INTO video(id,bvid,name,upper_name,submission_id,season_id,pubtime) VALUES
				(1,'BV1abcdefgh2','Earlier','Uploader',1,'123','2025-01-01 00:00:00'),
				(2,'BV1abcdefgh3','Later','Uploader',1,'123','2025-01-02 00:00:00');`
	}
	if _, err := db.SQL.ExecContext(ctx, catalog+`
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'Original'),(2,2,1,45,'Later');`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.cfg.MediaDir, "library", "Uploader", "Uploader合集", "Season 02")
	for _, id := range []int32{2, 1} {
		jobID, err := db.QueuePageDownload(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		work := filepath.Join(dir, ".biligo-work", jobID)
		if err := os.MkdirAll(work, 0o750); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(work, fmt.Sprintf("result-%d.mp4", 43+id))
		cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
			"testsrc2=size=128x72:rate=10:duration=4", "-c:v", "mpeg4", "-g", "10", dst)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate input: %v %s", err, out)
		}
	}
	chapterLookups := map[string]int{}
	client := bilibili.New(upstreamFixture(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
		case "/x/web-interface/view":
			bvid := req.URL.Query().Get("bvid")
			body = fmt.Sprintf(`{"code":0,"data":{"aid":42,"bvid":%q}}`, bvid)
		case "/x/player/wbi/v2":
			cid := req.URL.Query().Get("cid")
			chapterLookups[cid]++
			body = `{"code":0,"data":{"view_points":[]}}`
			if cid == "44" {
				body = `{"code":0,"data":{"view_points":[{"from":0,"to":2,"content":"First part"},{"from":2,"to":4,"content":"Second part"}]}}`
			}
		default:
			t.Fatalf("unexpected upstream: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	handler := task.FavoriteDownloadHandler(db, client, nil, processor, s.cfg.MediaDir)
	for _, want := range []int32{2, 1} {
		job, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim: %v (%v)", job, err)
		}
		var payload database.DownloadPagePayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.PageID != want {
			t.Fatalf("job payload: %+v (%v), want page %d", payload, err, want)
		}
		if err := handler(ctx, *job, func(done, total int64) error { return db.UpdateTaskProgress(ctx, *job, done, total) }); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"S02E01", "S02E02", "S02E03"} {
		if info, err := os.Stat(filepath.Join(dir, name+".mp4")); err != nil || info.Size() == 0 {
			t.Fatalf("media %s: %v", name, err)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, name+".nfo")); err != nil ||
			!strings.Contains(string(raw), fmt.Sprintf("<episode>%d</episode>", i+1)) ||
			!strings.Contains(string(raw), "<season>2</season>") {
			t.Fatalf("NFO %s: %s (%v)", name, raw, err)
		}
	}
	if chapterLookups["44"] != 1 || chapterLookups["45"] != 1 {
		t.Fatalf("repeated or missing chapter lookup: %v", chapterLookups)
	}
}
