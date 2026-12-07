// Package media runs the local FFmpeg tools for downloaded media.
package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrToolMissing  = errors.New("media tool is unavailable")
	ErrInvalidMedia = errors.New("invalid media")
)

type Options struct {
	FFmpegPath     string
	FFprobePath    string
	ProcessTimeout time.Duration
	ProbeTimeout   time.Duration
}

type Processor struct {
	ffmpeg         string
	ffprobe        string
	processTimeout time.Duration
	probeTimeout   time.Duration
}

func New(options Options) *Processor {
	processTimeout := options.ProcessTimeout
	if processTimeout <= 0 {
		processTimeout = 30 * time.Minute
	}
	probeTimeout := options.ProbeTimeout
	if probeTimeout <= 0 {
		probeTimeout = 30 * time.Second
	}
	ffmpeg := strings.TrimSpace(options.FFmpegPath)
	ffprobe := strings.TrimSpace(options.FFprobePath)
	if ffprobe == "" && ffmpeg != "" {
		base := filepath.Dir(ffmpeg)
		if info, err := os.Stat(ffmpeg); err == nil && info.IsDir() {
			base = ffmpeg
		}
		if sibling := filepath.Join(base, "ffprobe"); isRegularFile(sibling) {
			ffprobe = sibling
		}
	}
	return &Processor{toolPath(ffmpeg, "ffmpeg"), toolPath(ffprobe, "ffprobe"), processTimeout, probeTimeout}
}

func toolPath(path, fallback string) string {
	if path == "" {
		return fallback
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, fallback)
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

type ToolError struct {
	Tool     string
	ExitCode int
	Stderr   string
	Err      error
}

func (e *ToolError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s failed: %v", e.Tool, e.Err)
	}
	return fmt.Sprintf("%s failed: %v: %s", e.Tool, e.Err, e.Stderr)
}
func (e *ToolError) Unwrap() error { return e.Err }

func run(ctx context.Context, timeout time.Duration, executable, tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.WaitDelay = 2 * time.Second
	stdout := &boundedOutput{limit: 1 << 20}
	stderr := &boundedOutput{limit: 16 << 10, tail: true}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if err != nil {
		exitCode := -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			exitCode = exit.ExitCode()
		}
		switch {
		case ctx.Err() != nil:
			err = ctx.Err()
		case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
			err = errors.Join(ErrToolMissing, err)
		}
		return nil, &ToolError{tool, exitCode, strings.TrimSpace(string(stderr.data)), err}
	}
	if stdout.truncated && tool == "ffprobe" {
		return nil, fmt.Errorf("%w: ffprobe output exceeds limit", ErrInvalidMedia)
	}
	return stdout.data, nil
}

type boundedOutput struct {
	limit     int
	tail      bool
	data      []byte
	truncated bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	size := len(p)
	excess := len(b.data) + size - b.limit
	if excess <= 0 {
		b.data = append(b.data, p...)
		return size, nil
	}
	b.truncated = true
	if !b.tail {
		b.data = append(b.data, p[:b.limit-len(b.data)]...)
	} else if size >= b.limit {
		b.data = append(b.data[:0], p[size-b.limit:]...)
	} else {
		b.data = append(b.data[:0], b.data[excess:]...)
		b.data = append(b.data, p...)
	}
	return size, nil
}

func fileInfo(path string) (string, fs.FileInfo, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil, errors.New("empty media file path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", nil, fmt.Errorf("%w: media must be a nonempty regular file", ErrInvalidMedia)
	}
	return abs, info, nil
}

// Input files come from the downloader or locally managed media. Limit both
// protocol and formats so playlist demuxers cannot open secondary URLs or files.
const inputFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,flv,aac,mp3,ogg,wav,flac,mpegts,avi,h264,hevc,image2,jpeg_pipe,png_pipe,webp_pipe"

func localInput(path string) []string {
	return []string{"-protocol_whitelist", "file", "-format_whitelist", inputFormats, "-i", path}
}

func isProbeOptional(err error) bool { return errors.Is(err, ErrToolMissing) }

func fileFormat(format, name string) bool {
	return strings.Contains(","+format+",", ","+name+",")
}
