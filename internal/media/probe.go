package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
)

type Info struct {
	Format   string
	Duration time.Duration
	Size     int64
	Streams  []Stream
}

type Stream struct {
	Index       int    `json:"index"`
	Type        string `json:"codec_type"`
	Codec       string `json:"codec_name"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	SampleRate  string `json:"sample_rate"`
	Channels    int    `json:"channels"`
	Disposition struct {
		AttachedPicture int `json:"attached_pic"`
	} `json:"disposition"`
}

func (i *Info) hasStream(kind string, attached bool) bool {
	for _, stream := range i.Streams {
		if stream.Type == kind && (stream.Disposition.AttachedPicture != 0) == attached {
			return true
		}
	}
	return false
}

func (i *Info) HasAttachedPicture() bool {
	return i.hasStream("video", true)
}

func (p *Processor) Probe(ctx context.Context, input string) (*Info, error) {
	path, info, err := fileInfo(input)
	if err != nil {
		return nil, err
	}
	data, err := run(ctx, p.probeTimeout, p.ffprobe, "ffprobe", "-v", "error", "-of", "json",
		"-show_entries", "format=format_name,duration:stream=index,codec_name,codec_type,width,height,sample_rate,channels:stream_disposition=attached_pic",
		"-protocol_whitelist", "file", "-format_whitelist", inputFormats, "-i", path)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Streams []Stream `json:"streams"`
		Format  struct {
			Name     string `json:"format_name"`
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("%w: malformed ffprobe JSON: %v", ErrInvalidMedia, err)
	}
	if decoded.Format.Name == "" || len(decoded.Streams) == 0 {
		return nil, fmt.Errorf("%w: no media streams", ErrInvalidMedia)
	}
	var duration time.Duration
	if seconds, err := strconv.ParseFloat(decoded.Format.Duration, 64); err == nil && seconds >= 0 && seconds < float64(math.MaxInt64)/float64(time.Second) {
		duration = time.Duration(seconds * float64(time.Second))
	}
	return &Info{Format: decoded.Format.Name, Duration: duration, Size: info.Size(), Streams: decoded.Streams}, nil
}
