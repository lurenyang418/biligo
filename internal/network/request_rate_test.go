package network

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestBiliRateTransportSharesWindowAndSkipsMediaCDN(t *testing.T) {
	const window = 100 * time.Millisecond
	var reaches atomic.Int32
	transport := NewBiliRateTransport(rateRequestFixture(func(req *http.Request) (*http.Response, error) {
		reaches.Add(1)
		return &http.Response{StatusCode: http.StatusNoContent}, nil
	}), func(context.Context) (RequestRate, error) {
		return RequestRate{Limit: 1, Window: window}, nil
	})
	clientA := &http.Client{Transport: transport}
	clientB := &http.Client{Transport: transport}
	request := func(ctx context.Context, client *http.Client, url string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		return res.Body.Close()
	}
	// The two callers share a window even for different Bilibili API hosts.
	started := time.Now()
	if err := request(t.Context(), clientA, "https://api.bilibili.com/x/fixture"); err != nil {
		t.Fatal(err)
	}
	limited, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	if err := request(limited, clientB, "https://passport.bilibili.com/fixture"); !errors.Is(err, context.DeadlineExceeded) {
		cancel()
		t.Fatalf("expected blocked API request to honor its context: %v", err)
	}
	cancel()
	if got := reaches.Load(); got != 1 {
		t.Fatalf("cancelled request reached upstream: %d calls", got)
	}
	// Refill the history immediately before checking the media origin.
	transport.mu.Lock()
	transport.sent = []time.Time{time.Now()}
	transport.mu.Unlock()
	cdn, cancelCDN := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancelCDN()
	if err := request(cdn, clientB, "https://fixture.bilivideo.com/file.m4s"); err != nil {
		t.Fatalf("CDN request incorrectly waited for an API window: %v", err)
	}
	if err := request(t.Context(), clientB, "https://api.bilibili.com/x/fixture"); err != nil ||
		time.Since(started) < window || reaches.Load() != 3 {
		t.Fatalf("rate window did not admit the next API call: %d calls, %v", reaches.Load(), err)
	}
}

type rateRequestFixture func(*http.Request) (*http.Response, error)

func (f rateRequestFixture) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRequestWindowUsesNewLimitWithoutForgettingRecentCalls(t *testing.T) {
	rate := RequestRate{Limit: 4, Window: 200 * time.Millisecond}
	limiter := NewBiliRateTransport(nil, func(context.Context) (RequestRate, error) { return rate, nil })
	for range 3 {
		delay, err := limiter.tryAcquire(t.Context())
		if err != nil || delay != 0 {
			t.Fatalf("request unexpectedly delayed: %v %v", delay, err)
		}
	}
	rate.Limit = 1
	rate.Window = 3 * time.Second
	delay, err := limiter.tryAcquire(t.Context())
	if err != nil || delay < time.Second {
		t.Fatalf("recent calls were ignored after reducing the limit: %v %v", delay, err)
	}
	rate.Limit = 0
	delay, err = limiter.tryAcquire(t.Context())
	if err != nil || delay != 0 {
		t.Fatalf("disabled limit still waiting: %v %v", delay, err)
	}
}
