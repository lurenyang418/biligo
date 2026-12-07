package task

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/downloader"
	"biligo/internal/media"
)

func TestAudioDownloadExtractsAndJoinsMixedStreams(t *testing.T) {
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media tools missing: %v %v", first, second)
		}
		t.Skip("media tools unavailable")
	}

	inputs := t.TempDir()
	payloads := make(map[string][]byte)
	for _, item := range []struct {
		name, size string
		frequency  int
	}{{"first", "128x72", 440}, {"second", "192x108", 660}, {"silent", "128x72", 0}} {
		file := filepath.Join(inputs, item.name+".mp4")
		args := []string{"-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=" + item.size + ":rate=10:duration=1"}
		if item.frequency != 0 {
			args = append(args, "-f", "lavfi", "-i", "sine=frequency="+strconv.Itoa(item.frequency)+":sample_rate=44100:duration=1",
				"-shortest", "-c:a", "aac")
		}
		args = append(args, "-c:v", "mpeg4", file)
		cmd := exec.CommandContext(t.Context(), ffmpeg, args...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate mixed stream: %v %s", err, output)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		payloads["/"+item.name] = raw
	}
	firstStream := bilibili.Rendition{URL: "https://fixture.bilivideo.com/first"}
	secondStream := bilibili.Rendition{URL: "https://fixture.bilivideo.com/second"}
	mixedDASH := bilibili.Rendition{URL: firstStream.URL, CodecID: 7, Quality: 80}
	silentStream := bilibili.Rendition{URL: "https://fixture.bilivideo.com/silent"}
	filter := bilibili.DefaultStreamFilter()
	processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	for _, tc := range []struct {
		name        string
		streams     bilibili.PlayURLs
		filter      *bilibili.StreamFilter
		wantSeconds int
		wantErr     error
	}{
		{name: "one segment", streams: bilibili.PlayURLs{Progressive: []bilibili.Rendition{firstStream}}, wantSeconds: 1},
		{name: "two segments", streams: bilibili.PlayURLs{Progressive: []bilibili.Rendition{firstStream, secondStream}}, wantSeconds: 2},
		{name: "mixed video rendition", streams: bilibili.PlayURLs{Video: []bilibili.Rendition{mixedDASH}}, wantSeconds: 1},
		{name: "no audio", streams: bilibili.PlayURLs{Progressive: []bilibili.Rendition{silentStream}}, wantErr: media.ErrInvalidMedia},
		{name: "explicit filter", streams: bilibili.PlayURLs{Progressive: []bilibili.Rendition{firstStream}}, filter: &filter, wantErr: bilibili.ErrNoStreams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			work := "work"
			if err := os.Mkdir(filepath.Join(root, work), 0o700); err != nil {
				t.Fatal(err)
			}
			const destination = "work/result-42.m4a"
			calls := 0
			fetch := downloader.New(root, downloader.Options{Client: &http.Client{Transport: taskHTTPFixture(func(r *http.Request) (*http.Response, error) {
				calls++
				data, ok := payloads[r.URL.Path]
				if !ok {
					t.Fatalf("unexpected source %s", r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}, nil
			})}})
			page := database.DownloadPage{CID: 42, BVID: "test", AudioOnly: true, Filter: tc.filter}
			library, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer library.Close()
			err = processPage(t.Context(), page, tc.streams, fetch, processor, library, root, work, destination,
				filepath.Base(destination), func(database.DownloadTransferProgress) error { return nil })
			path := filepath.Join(root, destination)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("process result = %v, want %v", err, tc.wantErr)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("failed audio produced a media file: %v", err)
				}
				if tc.filter != nil && calls != 0 {
					t.Fatalf("explicit stream filter still caused %d downloads", calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			info, err := processor.Probe(t.Context(), path)
			want := time.Duration(tc.wantSeconds) * time.Second
			if err != nil || len(info.Streams) != 1 || info.Streams[0].Type != "audio" || info.Streams[0].Codec != "aac" ||
				info.Duration < want-150*time.Millisecond || info.Duration > want+200*time.Millisecond {
				t.Fatalf("expected %v of audio-only AAC: %+v, %v", want, info, err)
			}
		})
	}
}
