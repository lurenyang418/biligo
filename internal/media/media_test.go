package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mediaTools(t *testing.T) (string, string) {
	t.Helper()
	ffmpeg, first := exec.LookPath("ffmpeg")
	ffprobe, second := exec.LookPath("ffprobe")
	if first != nil || second != nil {
		if os.Getenv("BILIGO_MEDIA_TEST") == "1" {
			t.Fatalf("media binaries unavailable: %v %v", first, second)
		}
		t.Skip("ffmpeg and ffprobe not installed")
	}
	return ffmpeg, ffprobe
}

func generate(t *testing.T, ffmpeg string, args ...string) {
	t.Helper()
	_, err := run(context.Background(), 15*time.Second, ffmpeg, "ffmpeg",
		append([]string{"-nostdin", "-loglevel", "error", "-y"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMergeRemuxProbeAndCover(t *testing.T) {
	ffmpeg, ffprobe := mediaTools(t)
	dir := t.TempDir()
	video := filepath.Join(dir, "-video ; 片段.m4s")
	audio := filepath.Join(dir, "audio.m4s")
	output := filepath.Join(dir, "library", "merged.mp4")
	picture := filepath.Join(dir, "cover.png")
	flv := filepath.Join(dir, "mix.flv")
	recovered := filepath.Join(dir, "recovered.mp4")
	generate(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1", "-c:v", "mpeg4", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", video)
	generate(t, ffmpeg, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1", "-c:a", "aac", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", audio)
	generate(t, ffmpeg, "-f", "lavfi", "-i", "color=c=red:s=64x64", "-frames:v", "1", "-threads:v", "1", picture)
	generate(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1", "-c:v", "libx264", "-pix_fmt", "yuv420p", flv)
	p := New(Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	ctx := context.Background()
	if err := p.Merge(ctx, video, audio, output); err != nil {
		t.Fatal(err)
	}
	info, err := p.Probe(ctx, output)
	if err != nil || !info.hasStream("video", false) || !info.hasStream("audio", false) ||
		info.Duration < 900*time.Millisecond || info.Streams[0].Codec != "mpeg4" || info.Streams[1].Codec != "aac" {
		t.Fatalf("unexpected merge: %+v %v", info, err)
	}
	if err := p.Remux(ctx, flv, recovered); err != nil {
		t.Fatal(err)
	}
	info, err = p.Probe(ctx, recovered)
	if err != nil || !fileFormat(info.Format, "mp4") || info.Streams[0].Codec != "h264" {
		t.Fatalf("unexpected remux: %+v %v", info, err)
	}
	lossless := filepath.Join(dir, "lossless.m4a")
	generate(t, ffmpeg, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1", "-c:a", "flac", "-f", "mp4", lossless)
	if err := p.EmbedCover(ctx, lossless, picture); err != nil {
		t.Fatal(err)
	}
	info, err = p.Probe(ctx, lossless)
	if err != nil || !info.hasStream("audio", false) || !info.hasStream("video", true) ||
		info.Duration < 900*time.Millisecond || info.Streams[0].Codec != "flac" {
		t.Fatalf("unexpected M4A cover result: %+v %v", info, err)
	}

	withoutProbe := New(Options{FFmpegPath: ffmpeg, FFprobePath: filepath.Join(dir, "missing-ffprobe")})
	if _, err := withoutProbe.Probe(ctx, video); !errors.Is(err, ErrToolMissing) {
		t.Fatalf("missing ffprobe error: %v", err)
	}
	if err := withoutProbe.Merge(ctx, video, audio, filepath.Join(dir, "fallback.mp4")); err != nil {
		t.Fatalf("merge without ffprobe: %v", err)
	}
}

func writeFixture(t *testing.T, path, contents string, permissions os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), permissions); err != nil {
		t.Fatal(err)
	}
}

func TestFailedOrTimedOutProcessPreservesOutput(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		code         int
		timeout      bool
	}{
		{"exit with diagnostic", "for last do :; done\nprintf broken > \"$last\"\nprintf diagnostic >&2\nexit 17\n", 17, false},
		{"timeout", "for last do :; done\nprintf broken > \"$last\"\nexec sleep 10\n", -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ffmpeg := filepath.Join(dir, "fake-ffmpeg")
			input := filepath.Join(dir, "input.mp4")
			output := filepath.Join(dir, "existing.mp4")
			writeFixture(t, ffmpeg, "#!/bin/sh\n"+tc.script, 0o700)
			writeFixture(t, input, "input", 0o600)
			writeFixture(t, output, "original", 0o600)
			timeout := 5 * time.Second
			if tc.timeout {
				timeout = 300 * time.Millisecond
			}
			p := New(Options{FFmpegPath: ffmpeg, FFprobePath: filepath.Join(dir, "missing-probe"), ProcessTimeout: timeout})
			err := p.Remux(context.Background(), input, output)
			var toolErr *ToolError
			if !errors.As(err, &toolErr) || toolErr.ExitCode != tc.code {
				t.Fatalf("unexpected execution result: %v", err)
			}
			if tc.timeout && !errors.Is(err, context.DeadlineExceeded) || !tc.timeout && !strings.Contains(toolErr.Stderr, "diagnostic") {
				t.Fatalf("unexpected execution error: %v", err)
			}
			got, err := os.ReadFile(output)
			if err != nil || string(got) != "original" {
				t.Fatalf("changed existing output: %q %v", got, err)
			}
			stages, err := filepath.Glob(filepath.Join(dir, ".biligo-media-*"))
			if err != nil || len(stages) != 0 {
				t.Fatalf("left staging files: %v %v", stages, err)
			}
		})
	}
}

func TestBoundedDiagnosticsRetainTail(t *testing.T) {
	output := &boundedOutput{limit: 5, tail: true}
	_, _ = output.Write([]byte("123"))
	_, _ = output.Write([]byte("456"))
	_, _ = output.Write([]byte("789"))
	if string(output.data) != "56789" || !output.truncated {
		t.Fatalf("unexpected diagnostic tail: %q", output.data)
	}
}

func TestCanceledContextDoesNotStartTool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := run(ctx, time.Second, "missing-tool", "ffmpeg")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestSplitMediaAtChapterBoundaries(t *testing.T) {
	ffmpeg, ffprobe := mediaTools(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "input.mp4")
	generate(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=2",
		"-c:v", "mpeg4", "-g", "1", input)
	parts := []string{filepath.Join(dir, "chapters", "one.mp4"), filepath.Join(dir, "chapters", "two.mp4")}
	p := New(Options{FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	ctx := context.Background()
	actual := p.Split(ctx, input, parts, []time.Duration{time.Second})
	if actual != nil {
		t.Fatal(actual)
	}
	for _, path := range parts {
		info, err := p.Probe(ctx, path)
		if err != nil || !info.hasStream("video", false) || info.Duration < 900*time.Millisecond || info.Duration > 1100*time.Millisecond {
			t.Fatalf("unexpected segment: %+v %v", info, err)
		}
	}
	if err := p.Split(ctx, input, parts, []time.Duration{time.Second}); err == nil {
		t.Fatal("split unexpectedly overwrote existing outputs")
	}
	another := []string{filepath.Join(dir, "other", "one.mp4"), filepath.Join(dir, "other", "two.mp4")}
	if err := p.Split(ctx, input, another, []time.Duration{30 * time.Second}); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("wanted segment count error: %v", err)
	}
	for _, path := range another {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("failed split published a segment: %v", err)
		}
	}
}

func TestIsAudioNonMonotonicDTS(t *testing.T) {
	videoAndAudio := &Info{Streams: []Stream{{Type: "video"}, {Type: "audio"}}}
	audioOnly := &Info{Streams: []Stream{{Type: "audio"}}}

	cases := []struct {
		name     string
		stderr   string
		info     *Info
		expected streamRequirements
		want     bool
	}{
		{
			name:     "ffmpeg 7+ audio stream",
			stderr:   "[aost#0:1/copy @ 0x1] Non-monotonic DTS; previous: 45056, current: 44100",
			info:     videoAndAudio,
			expected: streamRequirements{video: true, audio: true},
			want:     true,
		},
		{
			name:     "ffmpeg 7+ video stream rejected",
			stderr:   "[vost#0:0/copy @ 0x1] Non-monotonic DTS; previous: 1000, current: 900",
			info:     videoAndAudio,
			expected: streamRequirements{video: true, audio: true},
			want:     false,
		},
		{
			name:     "ffmpeg 6 video+audio muxer audio stream",
			stderr:   "[mp4 @ 0x55f3afb76380] Non-monotonic DTS in output stream 0:1; previous: 45056, current: 44100; Error muxing a packet",
			info:     videoAndAudio,
			expected: streamRequirements{video: true, audio: true},
			want:     true,
		},
		{
			name:     "ffmpeg 6 video+audio muxer video stream rejected",
			stderr:   "[mp4 @ 0x55f3afb76380] Non-monotonic DTS in output stream 0:0; previous: 1000, current: 900; Error muxing a packet",
			info:     videoAndAudio,
			expected: streamRequirements{video: true, audio: true},
			want:     false,
		},
		{
			name:     "ffmpeg 6 audio-only muxer audio stream",
			stderr:   "[mp4 @ 0x55bf584b5580] Non-monotonic DTS in output stream 0:0; previous: 45056, current: 44100; Error muxing a packet",
			info:     audioOnly,
			expected: streamRequirements{audio: true, audioOnly: true},
			want:     true,
		},
		{
			name:     "unrelated error rejected",
			stderr:   "[mp4 @ 0x1] Invalid data found when processing input",
			info:     videoAndAudio,
			expected: streamRequirements{video: true, audio: true},
			want:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAudioNonMonotonicDTS(tc.stderr, tc.info, tc.expected); got != tc.want {
				t.Fatalf("isAudioNonMonotonicDTS() = %v, want %v", got, tc.want)
			}
		})
	}
}
