package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type streamRequirements struct {
	video, audio, cover, audioOnly bool
	minDuration                    time.Duration
}

func (p *Processor) optionalProbe(ctx context.Context, path string) (*Info, error) {
	info, err := p.Probe(ctx, path)
	if isProbeOptional(err) {
		return nil, nil
	}
	return info, err
}

func (p *Processor) Merge(ctx context.Context, video, audio, output string) error {
	videoPath, videoInfo, err := fileInfo(video)
	if err != nil {
		return fmt.Errorf("video input: %w", err)
	}
	audioPath, _, err := fileInfo(audio)
	if err != nil {
		return fmt.Errorf("audio input: %w", err)
	}
	for _, input := range []struct{ path, kind string }{{videoPath, "video"}, {audioPath, "audio"}} {
		info, err := p.optionalProbe(ctx, input.path)
		if err != nil {
			return fmt.Errorf("check %s input: %w", input.kind, err)
		}
		if info != nil && !info.hasStream(input.kind, false) {
			return fmt.Errorf("%w: missing %s input stream", ErrInvalidMedia, input.kind)
		}
	}
	args := append(localInput(videoPath), localInput(audioPath)...)
	args = append(args, "-map", "0:V:0", "-map", "1:a:0", "-c", "copy", "-strict", "unofficial")
	return p.write(ctx, output, args, streamRequirements{video: true, audio: true}, videoInfo.Size())
}

func (p *Processor) Remux(ctx context.Context, input, output string) error {
	path, _, err := fileInfo(input)
	if err != nil {
		return err
	}
	info, err := p.optionalProbe(ctx, path)
	if err != nil {
		return err
	}
	var require streamRequirements
	if info != nil {
		require.video = info.hasStream("video", false)
		require.audio = info.hasStream("audio", false)
	}
	args := append(localInput(path), "-map", "0:v?", "-map", "0:a?", "-map", "0:s?", "-c", "copy")
	return p.write(ctx, output, args, require, 0)
}

// EmbedCover replaces an M4A or MP4 audio file with a copy containing an
// attached JPEG. The audio streams and input metadata are copied.
func (p *Processor) EmbedCover(ctx context.Context, audio, cover string) error {
	audioPath, _, err := fileInfo(audio)
	if err != nil {
		return err
	}
	coverPath, _, err := fileInfo(cover)
	if err != nil {
		return err
	}
	switch strings.ToLower(filepath.Ext(audioPath)) {
	case ".m4a", ".mp4":
	default:
		return errors.New("cover embedding requires M4A or MP4")
	}
	require := streamRequirements{audio: true, cover: true}
	if info, err := p.optionalProbe(ctx, audioPath); err != nil {
		return err
	} else if info != nil {
		// Container timestamps can shift slightly when remuxed.
		require.minDuration = info.Duration - max(250*time.Millisecond, info.Duration/50)
	}
	args := append(localInput(audioPath), localInput(coverPath)...)
	args = append(args, "-map", "0:a", "-map", "1:v:0", "-map_metadata", "0", "-c:a", "copy", "-c:v", "mjpeg",
		"-q:v", "2", "-disposition:v:0", "attached_pic",
		"-metadata:s:v", "title=Album cover", "-metadata:s:v", "comment=Cover (front)")
	return p.write(ctx, audioPath, args, require, 0)
}

func outputFormat(path string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".m4a", ".mp4", ".m4v":
		// The MP4 muxer also supports lossless FLAC audio in .m4a.
		return "mp4", nil
	case ".mov":
		return "mov", nil
	case ".mkv":
		return "matroska", nil
	case ".webm":
		return "webm", nil
	default:
		return "", fmt.Errorf("unsupported media output extension %q", filepath.Ext(path))
	}
}

func (p *Processor) write(ctx context.Context, output string, args []string, streams streamRequirements, videoBytes int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	output, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	format, err := outputFormat(output)
	if err != nil {
		return err
	}
	parent := filepath.Dir(output)
	mode := fs.FileMode(0o640)
	if info, err := os.Lstat(output); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: media output must be a regular file", ErrInvalidMedia)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	stage, err := os.CreateTemp(parent, ".biligo-media-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	if err := stage.Close(); err != nil {
		return err
	}
	command := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error", "-xerror", "-y"}, args...)
	if format == "mp4" || format == "mov" {
		command = append(command, "-movflags", "+faststart")
	}
	command = append(command, "-f", format, stage.Name())
	if _, err := run(ctx, p.processTimeout, p.ffmpeg, "ffmpeg", command...); err != nil {
		return err
	}
	if err := p.validateOutput(ctx, stage.Name(), format, streams, videoBytes); err != nil {
		return err
	}

	file, err := os.OpenFile(stage.Name(), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := errors.Join(file.Chmod(mode), file.Sync(), file.Close())
	if syncErr != nil {
		return syncErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(stage.Name(), output)
}

func (p *Processor) validateOutput(ctx context.Context, path, format string, expected streamRequirements, videoBytes int64) error {
	_, stat, err := fileInfo(path)
	if err != nil {
		return err
	}
	if videoBytes > 0 && float64(stat.Size()) < float64(videoBytes)*0.98 {
		return fmt.Errorf("%w: merged output is unexpectedly smaller than video input", ErrInvalidMedia)
	}
	info, err := p.optionalProbe(ctx, path)
	if err != nil {
		return fmt.Errorf("check media output: %w", err)
	}
	if info == nil {
		return nil
	}
	video := info.hasStream("video", false)
	audio := info.hasStream("audio", false)
	if !fileFormat(info.Format, format) || !video && !audio || expected.video && !video ||
		expected.audio && !audio || expected.audioOnly && video || expected.cover && !info.hasStream("video", true) {
		return fmt.Errorf("%w: unexpected output container or streams", ErrInvalidMedia)
	}
	if info.Duration < expected.minDuration {
		return fmt.Errorf("%w: output duration is shorter than the source", ErrInvalidMedia)
	}
	return nil
}
