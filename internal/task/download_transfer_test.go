package task

import (
	"testing"
	"time"

	"biligo/internal/downloader"
)

func TestDownloadRateExcludesResumedBytesAndRestarts(t *testing.T) {
	start := time.Now()
	var sample downloadRate
	step := func(at time.Duration, received int64, baseline, updated bool, speed int64) {
		t.Helper()
		p := downloader.Progress{Received: received, Total: 4096, Baseline: baseline}
		if got := sample.observe(p, start.Add(at)); got != updated || sample.speed != speed {
			t.Fatalf("sample at %s: published=%v speed=%d, want %v %d", at, got, sample.speed, updated, speed)
		}
	}
	step(0, 1024, true, true, 0)
	step(100*time.Millisecond, 1100, false, false, 0)
	step(time.Second, 2024, false, true, 1000)
	step(2*time.Second, 2524, false, true, 700)
	step(3*time.Second, 0, true, true, 0)
	step(4*time.Second, 500, false, true, 500)
}
