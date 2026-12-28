package pkg

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

type LogEntry struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Attrs string `json:"attrs,omitempty"`
}

// LogBuffer is a thread-safe ring buffer of recent slog entries for the Admin Console.
type LogBuffer struct {
	mu      sync.RWMutex
	maxSize int
	entries []LogEntry
}

func NewLogBuffer(maxSize int) *LogBuffer {
	if maxSize <= 0 {
		maxSize = 300
	}
	return &LogBuffer{
		maxSize: maxSize,
		entries: make([]LogEntry, 0, maxSize),
	}
}

func (b *LogBuffer) Append(e LogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.entries) >= b.maxSize {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = e
	} else {
		b.entries = append(b.entries, e)
	}
}

func (b *LogBuffer) Entries(levelFilter string, limit int) []LogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > b.maxSize {
		limit = 150
	}
	flt := strings.ToUpper(strings.TrimSpace(levelFilter))
	out := make([]LogEntry, 0, minIntBuf(limit, len(b.entries)))
	for i := len(b.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := b.entries[i]
		if flt != "" && flt != "ALL" && e.Level != flt {
			continue
		}
		out = append(out, e)
	}
	return out
}

func minIntBuf(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TeeSlogHandler forwards logs to an inner slog.Handler while recording entries into LogBuffer.
type TeeSlogHandler struct {
	inner slog.Handler
	buf   *LogBuffer
	attrs []slog.Attr
}

func NewTeeSlogHandler(inner slog.Handler, buf *LogBuffer) *TeeSlogHandler {
	return &TeeSlogHandler{inner: inner, buf: buf}
}

func (h *TeeSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *TeeSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	var parts []string
	for _, a := range h.attrs {
		parts = append(parts, fmt.Sprintf("%s=%v", a.Key, a.Value))
	}
	r.Attrs(func(a slog.Attr) bool {
		parts = append(parts, fmt.Sprintf("%s=%v", a.Key, a.Value))
		return true
	})
	h.buf.Append(LogEntry{
		Time:  r.Time.Format(time.RFC3339),
		Level: r.Level.String(),
		Msg:   r.Message,
		Attrs: strings.Join(parts, " "),
	})
	return h.inner.Handle(ctx, r)
}

func (h *TeeSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := append([]slog.Attr(nil), h.attrs...)
	merged = append(merged, attrs...)
	return &TeeSlogHandler{inner: h.inner.WithAttrs(attrs), buf: h.buf, attrs: merged}
}

func (h *TeeSlogHandler) WithGroup(name string) slog.Handler {
	return &TeeSlogHandler{inner: h.inner.WithGroup(name), buf: h.buf, attrs: h.attrs}
}
