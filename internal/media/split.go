package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Split copies streams into segments at the given times using the same cut
// behavior as hei. Outputs must use one container and directory. They are
// published only after FFmpeg produces and verifies the complete set.
func (p *Processor) Split(ctx context.Context, input string, outputs []string, points []time.Duration) error {
	if len(points) == 0 || len(outputs)-1 != len(points) {
		return errors.New("expected one segment per split interval")
	}
	var previous time.Duration
	times := make([]string, len(points))
	for i, point := range points {
		if point <= previous {
			return errors.New("split times must be positive and strictly increasing")
		}
		times[i] = strconv.FormatFloat(point.Seconds(), 'f', 9, 64)
		previous = point
	}
	path, _, err := fileInfo(input)
	if err != nil {
		return err
	}
	destinations := make([]string, len(outputs))
	seen := make(map[string]bool, len(outputs))
	var parent, format string
	for i, output := range outputs {
		abs, err := filepath.Abs(output)
		if err != nil {
			return err
		}
		muxer, err := outputFormat(abs)
		if err != nil {
			return err
		}
		if i == 0 {
			parent, format = filepath.Dir(abs), muxer
		}
		if filepath.Dir(abs) != parent || muxer != format || seen[abs] {
			return errors.New("segments require distinct output names in one directory and container")
		}
		if _, err := os.Lstat(abs); err == nil {
			return fmt.Errorf("segment output already exists: %s", filepath.Base(abs))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		seen[abs] = true
		destinations[i] = abs
	}
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".biligo-media-segments-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error", "-xerror", "-y"}, localInput(path)...)
	args = append(args, "-map", "0:v?", "-map", "0:a?", "-map", "0:s?", "-c", "copy", "-f", "segment",
		"-segment_format", format, "-segment_times", strings.Join(times, ","), "-reset_timestamps", "1",
		"-break_non_keyframes", "1", filepath.Join(strings.ReplaceAll(stage, "%", "%%"), "segment-%06d"))
	if _, err := run(ctx, p.processTimeout, p.ffmpeg, "ffmpeg", args...); err != nil {
		return err
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	if len(entries) != len(destinations) {
		return fmt.Errorf("%w: generated %d segments, expected %d", ErrInvalidMedia, len(entries), len(destinations))
	}
	for _, entry := range entries {
		segment := filepath.Join(stage, entry.Name())
		if err := p.validateOutput(ctx, segment, format, streamRequirements{}, 0); err != nil {
			return err
		}
		file, err := os.OpenFile(segment, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		if err := errors.Join(file.Chmod(0o640), file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	created := 0
	var publishErr error
	for i, entry := range entries {
		if publishErr = ctx.Err(); publishErr != nil {
			break
		}
		if publishErr = os.Link(filepath.Join(stage, entry.Name()), destinations[i]); publishErr != nil {
			break
		}
		created++
	}
	if publishErr != nil {
		for _, path := range destinations[:created] {
			publishErr = errors.Join(publishErr, os.Remove(path))
		}
	}
	return publishErr
}
