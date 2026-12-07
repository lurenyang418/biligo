package task

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"biligo/internal/database"
	"biligo/internal/media"
)

func TestWorkerMergesDownloadedMedia(t *testing.T) {
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("cannot locate media tools: %v %v", first, second)
		}
		t.Skip("media tools unavailable")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, input := range []struct{ file, source, codec string }{
		{"video.mp4", "testsrc2=size=128x72:rate=10:duration=1", "mpeg4"},
		{"audio.m4a", "sine=frequency=440:sample_rate=44100:duration=1", "aac"},
	} {
		cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", input.source, "-c", input.codec, filepath.Join(root, input.file))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate input: %v %s", err, output)
		}
	}
	db, logger := workerFixture(t)
	id, err := EnqueueMerge(ctx, db, MergePayload{Video: "video.mp4", Audio: "audio.m4a", Output: "episode.mp4"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	processor := media.New(media.Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	worker := NewWorker(db, logger, map[string]Handler{MergeDownloadedMedia: MergeHandler(root, processor)}, Options{PollInterval: 10 * time.Millisecond})
	runTestWorker(t, worker)
	statusEventually(t, db, id, database.TaskCompleted)
	info, err := processor.Probe(ctx, filepath.Join(root, "episode.mp4"))
	if err != nil || len(info.Streams) != 2 {
		t.Fatalf("queued merge did not produce two streams: %+v %v", info, err)
	}
}
