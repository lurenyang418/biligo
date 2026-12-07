package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Concat joins independently downloaded segments, copying video and attempting to copy audio.
func (p *Processor) Concat(ctx context.Context, inputs []string, output string) error {
	if len(inputs) < 2 {
		return fmt.Errorf("%w: expected at least two segments", ErrInvalidMedia)
	}
	var manifest strings.Builder
	manifest.WriteString("ffconcat version 1.0\n")
	var parent string
	var first *Info
	var duration time.Duration
	for i, input := range inputs {
		path, _, err := fileInfo(input)
		if err != nil {
			return err
		}
		if i == 0 {
			parent = filepath.Dir(path)
		}
		name := filepath.Base(path)
		if filepath.Dir(path) != parent || strings.HasPrefix(name, ".") || strings.IndexFunc(name, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-')
		}) >= 0 {
			return fmt.Errorf("%w: unsafe segment path", ErrInvalidMedia)
		}
		info, err := p.Probe(ctx, path)
		if err != nil {
			return err
		}
		if first == nil {
			first = info
		} else if first.Format != info.Format || !slices.Equal(first.Streams, info.Streams) {
			return fmt.Errorf("%w: segment streams do not match", ErrInvalidMedia)
		}
		duration += info.Duration
		fmt.Fprintf(&manifest, "file %s\n", name)
	}
	list, err := os.CreateTemp(parent, ".biligo-segments-*")
	if err != nil {
		return err
	}
	defer os.Remove(list.Name())
	_, writeErr := list.WriteString(manifest.String())
	if err := errors.Join(writeErr, list.Close()); err != nil {
		return err
	}
	args := []string{"-f", "concat", "-safe", "1", "-protocol_whitelist", "file", "-format_whitelist", "concat," + inputFormats,
		"-i", list.Name(), "-map", "0:v?", "-map", "0:a?", "-map", "0:s?", "-c", "copy"}
	expected := streamRequirements{
		video: first.hasStream("video", false), audio: first.hasStream("audio", false),
		audioOnly: !first.hasStream("video", false), minDuration: duration - max(250*time.Millisecond, duration/50),
	}
	err = p.write(ctx, output, args, expected, 0)
	var failure *ToolError
	if expected.audio && errors.As(err, &failure) && strings.Contains(strings.ToLower(failure.Stderr), "non-monoton") &&
		strings.Contains(failure.Stderr, "[aost") {
		// Independently encoded AAC segments can overlap at the join because of encoder priming.
		args = append(args, "-c:a", "aac", "-b:a", "256k", "-af", "aresample=async=1:first_pts=0")
		return p.write(ctx, output, args, expected, 0)
	}
	return err
}
