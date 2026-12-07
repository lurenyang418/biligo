package applog

import (
	"context"
	"log/slog"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	Time    time.Time `json:"timestamp"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
	Target  string    `json:"target,omitempty"`
}

type Page struct {
	Logs       []Entry `json:"logs"`
	Total      int     `json:"total"`
	Page       int     `json:"page"`
	PerPage    int     `json:"per_page"`
	TotalPages int     `json:"total_pages"`
}

type Buffer struct {
	mu      sync.Mutex
	entries []Entry
	next    uint64
	updated chan struct{}
}

func NewBuffer(capacity int) *Buffer {
	return &Buffer{entries: make([]Entry, max(1, capacity)), updated: make(chan struct{})}
}

func (b *Buffer) append(entry Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries[b.next%uint64(len(b.entries))] = entry
	b.next++
	close(b.updated)
	b.updated = make(chan struct{})
}

func (b *Buffer) oldest() uint64 {
	return b.next - min(b.next, uint64(len(b.entries)))
}

func (b *Buffer) Page(level string, page, limit int) Page {
	result := Page{Logs: make([]Entry, 0), Page: page, PerPage: limit}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Bound the offset before multiplying a caller-supplied page number.
	offset := min(page-1, len(b.entries)) * limit
	for seq := b.next; seq > b.oldest(); seq-- {
		entry := b.entries[(seq-1)%uint64(len(b.entries))]
		if !Matches(entry, level) {
			continue
		}
		if result.Total >= offset && len(result.Logs) < limit {
			result.Logs = append(result.Logs, entry)
		}
		result.Total++
	}
	result.TotalPages = (result.Total + limit - 1) / limit
	return result
}

func (b *Buffer) Cursor() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.next
}

// Read copies up to limit entries. The signal closes on the next append,
// including an append that happens before the caller starts waiting.
func (b *Buffer) Read(cursor uint64, limit int) ([]Entry, uint64, uint64, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	first := max(cursor, b.oldest())
	end := min(b.next, first+uint64(limit))
	entries := make([]Entry, 0, end-first)
	for seq := first; seq < end; seq++ {
		entries = append(entries, b.entries[seq%uint64(len(b.entries))])
	}
	return entries, end, first - cursor, b.updated
}

func Matches(entry Entry, filter string) bool {
	switch filter {
	case "debug", "info", "warn", "error":
		return entry.Level == filter
	default:
		return entry.Level != "debug"
	}
}

type handler struct {
	base   slog.Handler
	buffer *Buffer
	attrs  []slog.Attr
	groups []string
}

func (b *Buffer) Capture(base slog.Handler) slog.Handler {
	return &handler{base: base, buffer: b}
}

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	level := "info"
	switch {
	case record.Level >= slog.LevelError:
		level = "error"
	case record.Level >= slog.LevelWarn:
		level = "warn"
	case record.Level < slog.LevelInfo:
		level = "debug"
	}
	var target string
	if frame := runtime.FuncForPC(record.PC); frame != nil {
		target = frame.Name()
	}
	var sb strings.Builder
	sb.WriteString(record.Message)
	prefix := strings.Join(h.groups, ".")
	for _, attr := range h.attrs {
		appendAttr(&sb, prefix, attr)
	}
	record.Attrs(func(attr slog.Attr) bool {
		appendAttr(&sb, prefix, attr)
		return sb.Len() < 4096
	})
	raw := sb.String()
	message := strings.ToValidUTF8(raw[:min(len(raw), 4096)], "")
	h.buffer.append(Entry{Time: record.Time, Level: level, Message: message, Target: target})
	return h.base.Handle(ctx, record)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := slices.Clone(h.attrs)
	merged = append(merged, attrs...)
	return &handler{
		base:   h.base.WithAttrs(attrs),
		buffer: h.buffer,
		attrs:  merged,
		groups: slices.Clone(h.groups),
	}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := slices.Clone(h.groups)
	groups = append(groups, name)
	return &handler{
		base:   h.base.WithGroup(name),
		buffer: h.buffer,
		attrs:  slices.Clone(h.attrs),
		groups: groups,
	}
}

func appendAttr(sb *strings.Builder, prefix string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	key := attr.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	} else if prefix != "" {
		key = prefix
	}
	if attr.Value.Kind() == slog.KindGroup {
		for _, child := range attr.Value.Group() {
			appendAttr(sb, key, child)
		}
		return
	}
	if key == "" {
		return
	}
	if sb.Len() > 0 {
		sb.WriteByte(' ')
	}
	sb.WriteString(key)
	sb.WriteByte('=')
	if isSensitiveKey(key) {
		sb.WriteString("[redacted]")
		return
	}
	value := attr.Value.String()
	if value == "" || strings.ContainsAny(value, " \t\r\n\"") {
		sb.WriteString(strconv.Quote(value))
	} else {
		sb.WriteString(value)
	}
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, needle := range []string{
		"token", "cookie", "sessdata", "bili_jct", "ac_time_value",
		"password", "passwd", "secret", "authorization", "proxy",
		"credential", "api_key", "apikey",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
