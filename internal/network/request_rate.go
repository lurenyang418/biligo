package network

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const MaxRequestWindow = 5 * time.Second

type RequestRate struct {
	Limit  int
	Window time.Duration
}

// BiliRateTransport shares one rolling admission window across API clients.
// Media CDN transfers use the underlying transport directly.
type BiliRateTransport struct {
	upstream http.RoundTripper
	read     func(context.Context) (RequestRate, error)
	mu       sync.Mutex
	sent     []time.Time
}

func NewBiliRateTransport(upstream http.RoundTripper, read func(context.Context) (RequestRate, error)) *BiliRateTransport {
	if upstream == nil {
		upstream = http.DefaultTransport
	}
	return &BiliRateTransport{upstream: upstream, read: read}
}

func (t *BiliRateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch strings.ToLower(req.URL.Hostname()) {
	case "api.bilibili.com", "passport.bilibili.com", "www.bilibili.com", "api.live.bilibili.com":
		if err := t.wait(req.Context()); err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, err
		}
	}
	return t.upstream.RoundTrip(req)
}

func (t *BiliRateTransport) wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		delay, err := t.tryAcquire(ctx)
		if err != nil || delay <= 0 {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (t *BiliRateTransport) tryAcquire(ctx context.Context) (time.Duration, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	rate, err := t.read(ctx)
	if err != nil {
		return 0, err
	}
	if rate.Limit <= 0 || rate.Window <= 0 {
		t.sent = t.sent[:0]
		return 0, nil
	}
	now := time.Now()
	oldest := firstInWindow(t.sent, now.Add(-MaxRequestWindow))
	if oldest > 0 {
		t.sent = t.sent[:copy(t.sent, t.sent[oldest:])]
	}
	start := firstInWindow(t.sent, now.Add(-rate.Window))
	if len(t.sent)-start < rate.Limit {
		t.sent = append(t.sent, now)
		return 0, nil
	}
	// A settings change can leave more than Limit previous requests in the
	// new window. Wait until enough entries have aged out to admit one more.
	return t.sent[len(t.sent)-rate.Limit].Add(rate.Window).Sub(now), nil
}

func firstInWindow(sent []time.Time, cutoff time.Time) int {
	return sort.Search(len(sent), func(i int) bool { return sent[i].After(cutoff) })
}
