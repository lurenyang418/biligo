package task

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
	"biligo/internal/downloader"
	"biligo/internal/media"
)

type pageStream struct {
	rendition bilibili.Rendition
	kind      string
	phase     string
}

func downloadStreams(page database.DownloadPage, streams bilibili.PlayURLs) ([]pageStream, error) {
	audio, hasAudio := bilibili.ChooseStream(streams.Audio, page.Filter, false)
	video, hasVideo := bilibili.ChooseStream(streams.Video, page.Filter, true)
	if page.AudioOnly {
		if hasAudio {
			return []pageStream{{audio, "audio", "下载音频流"}}, nil
		}
		// Mixed renditions cannot satisfy an independent audio filter.
		if page.Filter != nil || len(streams.Audio) != 0 {
			return nil, bilibili.ErrNoStreams
		}
	}
	if !page.AudioOnly && hasVideo && hasAudio {
		return []pageStream{{video, "video", "下载视频流"}, {audio, "audio", "下载音频流"}}, nil
	}
	if hasVideo && len(streams.Audio) == 0 && (!page.AudioOnly || len(streams.Progressive) == 0) {
		return []pageStream{{video, "video", "下载视频流"}}, nil
	}
	if page.Filter != nil || len(streams.Progressive) == 0 {
		return nil, bilibili.ErrNoStreams
	}
	list := make([]pageStream, len(streams.Progressive))
	for i, rendition := range streams.Progressive {
		kind := "progressive"
		if len(list) > 1 {
			kind += "-segment-" + strconv.Itoa(i+1)
		}
		list[i] = pageStream{rendition, kind, "下载中"}
	}
	return list, nil
}

type downloadRate struct {
	at    time.Time
	bytes int64
	speed int64
}

func (r *downloadRate) observe(p downloader.Progress, now time.Time) bool {
	if p.Baseline || p.Received < r.bytes || r.at.IsZero() {
		*r = downloadRate{at: now, bytes: p.Received}
		return true
	}
	elapsed := now.Sub(r.at)
	if elapsed < 500*time.Millisecond {
		return false
	}
	speed := float64(p.Received-r.bytes) / elapsed.Seconds()
	if r.speed > 0 {
		speed = 0.6*speed + 0.4*float64(r.speed)
	}
	r.speed = math.MaxInt64
	if speed < float64(math.MaxInt64) {
		r.speed = int64(speed)
	}
	r.at, r.bytes = now, p.Received
	return true
}

func processPage(ctx context.Context, page database.DownloadPage, streams bilibili.PlayURLs, fetch *downloader.Downloader,
	processor *media.Processor, library *os.Root, root, work, stage, filename string, report func(database.DownloadTransferProgress) error) error {
	selected, err := downloadStreams(page, streams)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var completed int64
	var transferred int64
	var transferTime time.Duration
	inputs := make([]string, 0, len(selected))
	for i, stream := range selected {
		rate := downloadRate{}
		if err := report(database.DownloadTransferProgress{Phase: stream.phase, FileName: filename, Done: completed, Total: -1}); err != nil {
			return err
		}
		var reportErr error
		var baseline int64
		var began time.Time
		rendition := stream.rendition
		id := fmt.Sprintf("%d-%s-%d-%d-%d", page.CID, stream.kind, rendition.Quality, rendition.CodecID, rendition.Bandwidth)
		target := filepath.Join(work, id+".bin")
		err := fetch.Download(ctx, downloader.Request{ID: page.BVID + "/" + id, URLs: rendition.URLs(),
			Destination: target, Headers: http.Header{"Referer": {"https://www.bilibili.com/"}, "User-Agent": {"Mozilla/5.0"}},
			Progress: func(p downloader.Progress) {
				if p.Baseline {
					baseline, began = p.Received, time.Now()
				}
				if reportErr != nil || !rate.observe(p, time.Now()) {
					return
				}
				if p.Received > math.MaxInt64-completed {
					reportErr = media.ErrInvalidMedia
					cancel()
					return
				}
				total := int64(-1)
				if i == len(selected)-1 && p.Total >= 0 && p.Total <= math.MaxInt64-completed {
					total = completed + p.Total
				}
				reportErr = report(database.DownloadTransferProgress{Phase: stream.phase, FileName: filename,
					Done: completed + p.Received, Total: total, Speed: rate.speed})
				if reportErr != nil {
					cancel()
				}
			}})
		if reportErr != nil {
			return reportErr
		}
		if err != nil && !errors.Is(err, downloader.ErrDestinationExists) {
			return err
		}
		info, err := library.Lstat(target)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > math.MaxInt64-completed {
			return media.ErrInvalidMedia
		}
		completed += info.Size()
		if !began.IsZero() && info.Size() > baseline {
			transferred += info.Size() - baseline
			transferTime += time.Since(began)
		}
		inputs = append(inputs, filepath.Join(root, target))
	}
	average := int64(0)
	if transferTime > 0 {
		speed := float64(transferred) / transferTime.Seconds()
		average = math.MaxInt64
		if speed < float64(math.MaxInt64) {
			average = int64(speed)
		}
	}
	if err := report(database.DownloadTransferProgress{Phase: "合并中", FileName: filename, Done: completed,
		Total: completed, AverageSpeed: &average, TransferBytes: transferred, TransferNanos: transferTime.Nanoseconds()}); err != nil {
		return err
	}
	final := filepath.Join(root, stage)
	if page.AudioOnly {
		if len(inputs) == 1 {
			return processor.RemuxAudio(ctx, inputs[0], final)
		}
		return processor.ConcatAudio(ctx, inputs, final)
	}
	if len(inputs) == 1 {
		return processor.Remux(ctx, inputs[0], final)
	}
	if selected[0].kind == "video" {
		return processor.Merge(ctx, inputs[0], inputs[1], final)
	}
	return processor.Concat(ctx, inputs, final)
}
