package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// minimal 2x2 lossless WebP (VP8L) fixture so WebP cover decoding is always exercised
// even when the host fixture-generator FFmpeg does not include libwebp.
const tinyWebPBase64 = "UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA="

func customMediaTools(t *testing.T) (genFFmpeg, targetFFmpeg, targetFFprobe string) {
	t.Helper()
	genFFmpeg, _ = mediaTools(t)
	targetFFmpeg = strings.TrimSpace(os.Getenv("BILIGO_CUSTOM_FFMPEG_PATH"))
	targetFFprobe = strings.TrimSpace(os.Getenv("BILIGO_CUSTOM_FFPROBE_PATH"))
	if targetFFmpeg == "" {
		targetFFmpeg = genFFmpeg
	}
	if targetFFprobe == "" {
		_, targetFFprobe = mediaTools(t)
	}
	return genFFmpeg, targetFFmpeg, targetFFprobe
}

func generatorHasEncoder(t *testing.T, ffmpeg, encoder string) bool {
	t.Helper()
	out, err := run(context.Background(), 10*time.Second, ffmpeg, "ffmpeg", "-hide_banner", "-encoders")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == encoder {
			return true
		}
	}
	return false
}

func writeTestImages(t *testing.T, dir string) (jpgPath, pngPath, webpPath string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 220, G: 80, B: 120, A: 255})
		}
	}

	jpgPath = filepath.Join(dir, "cover.jpg")
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpgPath, jpgBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	pngPath = filepath.Join(dir, "cover.png")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	webpPath = filepath.Join(dir, "cover.webp")
	rawWebP, err := base64.StdEncoding.DecodeString(tinyWebPBase64)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(webpPath, rawWebP, 0o600); err != nil {
		t.Fatal(err)
	}
	return jpgPath, pngPath, webpPath
}

// TestFFmpegCompatibility exercises every media operation biligo relies on.
// When BILIGO_CUSTOM_FFMPEG_PATH / BILIGO_CUSTOM_FFPROBE_PATH are set, the host
// FFmpeg generates rich test inputs and the custom binaries execute all media.Processor
// operations against them.
func TestFFmpegCompatibility(t *testing.T) {
	genFFmpeg, targetFFmpeg, targetFFprobe := customMediaTools(t)
	if _, err := exec.LookPath(targetFFmpeg); err != nil {
		t.Fatalf("target ffmpeg unavailable: %v", err)
	}
	if _, err := exec.LookPath(targetFFprobe); err != nil {
		t.Fatalf("target ffprobe unavailable: %v", err)
	}

	dir := t.TempDir()
	ctx := context.Background()
	p := New(Options{FFmpegPath: targetFFmpeg, FFprobePath: targetFFprobe})

	jpgCover, pngCover, webpCover := writeTestImages(t, dir)

	h264Video := filepath.Join(dir, "h264.m4s")
	aacAudio := filepath.Join(dir, "aac.m4s")
	flacAudio := filepath.Join(dir, "flac.m4s")
	eac3Audio := filepath.Join(dir, "eac3.m4s")
	flvInput := filepath.Join(dir, "legacy.flv")
	tsInput := filepath.Join(dir, "stream.ts")
	legacyAudioFLV := filepath.Join(dir, "legacy-audio.flv")
	seg1 := filepath.Join(dir, "seg1.mp4")
	seg2 := filepath.Join(dir, "seg2.mp4")
	seg2DiffRes := filepath.Join(dir, "seg2-hd.mp4")
	splitSource := filepath.Join(dir, "chapters.mp4")

	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", h264Video)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-c:a", "aac", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", aacAudio)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "sine=frequency=520:sample_rate=44100:duration=1",
		"-c:a", "flac", "-strict", "unofficial", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", flacAudio)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "sine=frequency=600:sample_rate=48000:duration=1",
		"-c:a", "eac3", "-movflags", "+frag_keyframe+delay_moov", "-f", "mp4", eac3Audio)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", flvInput)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "mpegts", tsInput)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "nellymoser", legacyAudioFLV)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", seg1)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", seg2)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=192x108:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=44100:duration=1",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", seg2DiffRes)
	generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=2",
		"-shortest", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "10", "-c:a", "aac", splitSource)

	t.Run("merge h264+aac", func(t *testing.T) {
		out := filepath.Join(dir, "merge-h264-aac.mp4")
		if err := p.Merge(ctx, h264Video, aacAudio, out); err != nil {
			t.Fatal(err)
		}
		info, err := p.Probe(ctx, out)
		if err != nil || info.Streams[0].Codec != "h264" || info.Streams[1].Codec != "aac" || info.Streams[0].Width != 128 {
			t.Fatalf("unexpected probe: %+v %v", info, err)
		}
	})

	t.Run("merge h264+flac", func(t *testing.T) {
		out := filepath.Join(dir, "merge-h264-flac.mp4")
		if err := p.Merge(ctx, h264Video, flacAudio, out); err != nil {
			t.Fatal(err)
		}
		info, err := p.Probe(ctx, out)
		if err != nil || info.Streams[0].Codec != "h264" || info.Streams[1].Codec != "flac" {
			t.Fatalf("unexpected probe: %+v %v", info, err)
		}
	})

	t.Run("merge h264+eac3", func(t *testing.T) {
		out := filepath.Join(dir, "merge-h264-eac3.mp4")
		if err := p.Merge(ctx, h264Video, eac3Audio, out); err != nil {
			t.Fatal(err)
		}
		info, err := p.Probe(ctx, out)
		if err != nil || info.Streams[0].Codec != "h264" || info.Streams[1].Codec != "eac3" {
			t.Fatalf("unexpected probe: %+v %v", info, err)
		}
	})

	if generatorHasEncoder(t, genFFmpeg, "libx265") {
		t.Run("merge hevc+aac", func(t *testing.T) {
			hevcVideo := filepath.Join(dir, "hevc.m4s")
			generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
				"-c:v", "libx265", "-pix_fmt", "yuv420p", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", hevcVideo)
			out := filepath.Join(dir, "merge-hevc-aac.mp4")
			if err := p.Merge(ctx, hevcVideo, aacAudio, out); err != nil {
				t.Fatal(err)
			}
			info, err := p.Probe(ctx, out)
			if err != nil || info.Streams[0].Codec != "hevc" || info.Streams[0].Width != 128 {
				t.Fatalf("unexpected hevc probe: %+v %v", info, err)
			}
		})
	}

	if generatorHasEncoder(t, genFFmpeg, "libsvtav1") {
		t.Run("merge av1+aac", func(t *testing.T) {
			av1Video := filepath.Join(dir, "av1.m4s")
			generate(t, genFFmpeg, "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10:duration=1",
				"-c:v", "libsvtav1", "-preset", "12", "-pix_fmt", "yuv420p", "-movflags", "+frag_keyframe+empty_moov", "-f", "mp4", av1Video)
			out := filepath.Join(dir, "merge-av1-aac.mp4")
			if err := p.Merge(ctx, av1Video, aacAudio, out); err != nil {
				t.Fatal(err)
			}
			info, err := p.Probe(ctx, out)
			if err != nil || info.Streams[0].Codec != "av1" || info.Streams[0].Width != 128 {
				t.Fatalf("unexpected av1 probe: %+v %v", info, err)
			}
		})
	}

	t.Run("remux flv and mpegts and mkv", func(t *testing.T) {
		for _, tc := range []struct {
			name, in, out string
		}{
			{"flv->mp4", flvInput, filepath.Join(dir, "from-flv.mp4")},
			{"ts->mp4", tsInput, filepath.Join(dir, "from-ts.mp4")},
			{"mp4->mkv", seg1, filepath.Join(dir, "from-mp4.mkv")},
		} {
			if err := p.Remux(ctx, tc.in, tc.out); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			info, err := p.Probe(ctx, tc.out)
			if err != nil || !info.hasStream("video", false) || !info.hasStream("audio", false) {
				t.Fatalf("%s probe failed: %+v %v", tc.name, info, err)
			}
		}
	})

	t.Run("remux audio copy and aac fallback", func(t *testing.T) {
		copied := filepath.Join(dir, "audio-copy.m4a")
		if err := p.RemuxAudio(ctx, seg1, copied); err != nil {
			t.Fatalf("copy remux audio: %v", err)
		}
		info, err := p.Probe(ctx, copied)
		if err != nil || info.hasStream("video", false) || !info.hasStream("audio", false) || info.Streams[0].Codec != "aac" {
			t.Fatalf("unexpected audio copy: %+v %v", info, err)
		}

		transcoded := filepath.Join(dir, "audio-fallback.m4a")
		if err := p.RemuxAudio(ctx, legacyAudioFLV, transcoded); err != nil {
			t.Fatalf("fallback remux audio from nellymoser flv: %v", err)
		}
		info, err = p.Probe(ctx, transcoded)
		if err != nil || info.hasStream("video", false) || !info.hasStream("audio", false) || info.Streams[0].Codec != "aac" {
			t.Fatalf("unexpected audio fallback: %+v %v", info, err)
		}
	})

	t.Run("embed cover jpg png webp", func(t *testing.T) {
		for _, tc := range []struct {
			name, srcAudio, cover string
		}{
			{"aac+jpg", aacAudio, jpgCover},
			{"flac+png", flacAudio, pngCover},
			{"aac+webp", aacAudio, webpCover},
		} {
			target := filepath.Join(dir, "covered-"+tc.name+".m4a")
			if err := p.RemuxAudio(ctx, tc.srcAudio, target); err != nil {
				t.Fatalf("%s prepare m4a: %v", tc.name, err)
			}
			if err := p.EmbedCover(ctx, target, tc.cover); err != nil {
				t.Fatalf("%s embed cover: %v", tc.name, err)
			}
			info, err := p.Probe(ctx, target)
			if err != nil || !info.hasStream("audio", false) || !info.HasAttachedPicture() {
				t.Fatalf("%s probe covered m4a: %+v %v", tc.name, info, err)
			}
		}
	})

	t.Run("concat and concat audio", func(t *testing.T) {
		joined := filepath.Join(dir, "concat.mp4")
		if err := p.Concat(ctx, []string{seg1, seg2}, joined); err != nil {
			t.Fatalf("concat: %v", err)
		}
		info, err := p.Probe(ctx, joined)
		if err != nil || info.Duration < 1800*time.Millisecond {
			t.Fatalf("concat probe: %+v %v", info, err)
		}

		joinedAudio := filepath.Join(dir, "concat-audio.m4a")
		if err := p.ConcatAudio(ctx, []string{seg1, seg2DiffRes}, joinedAudio); err != nil {
			t.Fatalf("concat audio: %v", err)
		}
		info, err = p.Probe(ctx, joinedAudio)
		if err != nil || info.hasStream("video", false) || info.Duration < 1800*time.Millisecond {
			t.Fatalf("concat audio probe: %+v %v", info, err)
		}

		// Explicitly exercise the aresample + AAC fallback filter chain used by Concat on DTS drift.
		resampled := filepath.Join(dir, "concat-aresample.m4a")
		if _, err := run(ctx, p.processTimeout, targetFFmpeg, "ffmpeg",
			"-hide_banner", "-nostdin", "-loglevel", "error", "-xerror", "-y",
			"-protocol_whitelist", "file", "-format_whitelist", inputFormats, "-i", joinedAudio,
			"-map", "0:a:0", "-c:a", "aac", "-b:a", "256k", "-af", "aresample=async=1:first_pts=0",
			"-movflags", "+faststart", "-f", "mp4", resampled); err != nil {
			t.Fatalf("aresample fallback filter chain failed: %v", err)
		}
		info, err = p.Probe(ctx, resampled)
		if err != nil || !info.hasStream("audio", false) || info.Streams[0].Codec != "aac" {
			t.Fatalf("aresample probe: %+v %v", info, err)
		}
	})

	t.Run("split chapters", func(t *testing.T) {
		parts := []string{
			filepath.Join(dir, "split", "p1.mp4"),
			filepath.Join(dir, "split", "p2.mp4"),
		}
		if err := p.Split(ctx, splitSource, parts, []time.Duration{time.Second}); err != nil {
			t.Fatalf("split: %v", err)
		}
		for _, part := range parts {
			info, err := p.Probe(ctx, part)
			if err != nil || !info.hasStream("video", false) || !info.hasStream("audio", false) {
				t.Fatalf("split part %s: %+v %v", part, info, err)
			}
		}
	})
}
