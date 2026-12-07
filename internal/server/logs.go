package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"biligo/internal/applog"
	"github.com/gin-gonic/gin"
)

func (s *Server) logsHistory(c *gin.Context) {
	limit := readPositiveInt(c.Query("limit"), 100)
	page := readPositiveInt(c.Query("page"), 1)
	biliOK(c, s.logs.Page(c.Query("level"), page, min(limit, 10000)))
}

func readPositiveInt(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return max(1, value)
}

func (s *Server) logsStream(c *gin.Context) {
	cursor := s.logs.Cursor()
	level := c.Query("level")
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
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
	if !send("event: ready\ndata: connected\n\n") {
		return
	}
	ctx := c.Request.Context()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for ctx.Err() == nil {
		entries, next, skipped, updated := s.logs.Read(cursor, 128)
		cursor = next
		if skipped != 0 && !send("event: lagged\ndata: %d\n\n", skipped) {
			return
		}
		for _, entry := range entries {
			if !applog.Matches(entry, level) {
				continue
			}
			data, err := json.Marshal(entry)
			if err != nil || !send("event: log\ndata: %s\n\n", data) {
				return
			}
		}
		if len(entries) == 128 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-updated:
		case <-keepAlive.C:
			if !send(": keepalive\n\n") {
				return
			}
		}
	}
}
