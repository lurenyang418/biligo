package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func streamSnapshots[T any](c *gin.Context, logger *slog.Logger, event string, load func(context.Context) (T, error)) {
	ctx := c.Request.Context()
	snapshot, err := load(ctx)
	if err != nil {
		logger.Error("start API stream", "event", event, "error", err)
		c.Status(http.StatusServiceUnavailable)
		return
	}
	last, err := json.Marshal(snapshot)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	writer := http.NewResponseController(c.Writer)
	send := func(format string, args ...any) bool {
		_ = writer.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(c.Writer, format, args...); err != nil {
			return false
		}
		return writer.Flush() == nil
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	if !send("event: ready\ndata: connected\n\n") || !send("event: %s\ndata: %s\n\n", event, last) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepAlive.C:
			if !send(": keep-alive\n\n") {
				return
			}
		case <-tick.C:
			current, err := load(ctx)
			if err != nil {
				return
			}
			data, err := json.Marshal(current)
			if err != nil {
				return
			}
			if !bytes.Equal(last, data) {
				if !send("event: %s\ndata: %s\n\n", event, data) {
					return
				}
				last = data
			}
		}
	}
}
