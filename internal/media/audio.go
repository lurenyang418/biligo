package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RemuxAudio selects the first audio track and publishes a container with no
// video. An input with no audio cannot be published as an M4A.
func (p *Processor) RemuxAudio(ctx context.Context, input, output string) error {
	path, _, err := fileInfo(input)
	if err != nil {
		return err
	}
	info, err := p.optionalProbe(ctx, path)
	if err != nil {
		return err
	}
	if info != nil && !info.hasStream("audio", false) {
		return fmt.Errorf("%w: missing audio input stream", ErrInvalidMedia)
	}
	args := append(localInput(path), "-map", "0:a:0", "-map_metadata", "0", "-c:a", "copy")
	expected := streamRequirements{audio: true, audioOnly: true}
	err = p.write(ctx, output, args, expected, 0)
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		// Some old mixed streams carry audio unsupported by the MP4 muxer.
		text := strings.ToLower(toolErr.Stderr)
		if strings.Contains(text, "codec not currently supported in container") || strings.Contains(text, "could not find tag for codec") {
			args = append(args, "-c:a", "aac", "-b:a", "256k")
			return p.write(ctx, output, args, expected, 0)
		}
	}
	return err
}

// ConcatAudio extracts audio first, so different video resolutions and codecs
// in the source segments do not prevent otherwise compatible audio from joining.
func (p *Processor) ConcatAudio(ctx context.Context, inputs []string, output string) error {
	if len(inputs) < 2 {
		return fmt.Errorf("%w: expected at least two segments", ErrInvalidMedia)
	}
	dir := filepath.Dir(output)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".biligo-audio-segments-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	audio := make([]string, 0, len(inputs))
	for index, input := range inputs {
		path := filepath.Join(work, fmt.Sprintf("segment-%06d.m4a", index))
		if err := p.RemuxAudio(ctx, input, path); err != nil {
			return fmt.Errorf("extract audio from segment %d: %w", index+1, err)
		}
		audio = append(audio, path)
	}
	return p.Concat(ctx, audio, output)
}
