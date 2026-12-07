package logging

import (
	"context"
	"log/slog"
	"strconv"
	"time"
)

// RateLimitedHandler suppresses only records explicitly marked polling=true.
// User actions and ordinary module operations are always forwarded.
type RateLimitedHandler struct {
	next    slog.Handler
	limiter *RateLimiter
	module  string
	polling bool
}

func NewRateLimitedHandler(next slog.Handler) *RateLimitedHandler {
	return &RateLimitedHandler{next: next, limiter: NewRateLimiter()}
}

func (h *RateLimitedHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func isPollingRecord(record slog.Record) bool {
	polling := false
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "polling" && attr.Value.Kind() == slog.KindBool {
			polling = attr.Value.Bool()
			return false
		}
		return true
	})
	return polling
}

func (h *RateLimitedHandler) Handle(ctx context.Context, record slog.Record) error {
	polling := h.polling
	module := h.module
	record.Attrs(func(attr slog.Attr) bool {
		switch attr.Key {
		case "polling":
			if attr.Value.Kind() == slog.KindBool && attr.Value.Bool() { polling = true }
		case "module":
			if module == "" { module = attr.Value.String() }
		}
		return true
	})
	// Warnings and errors describe actionable failures or recovery states.
	// Never suppress them, even when a caller mistakenly marks them polling.
	if polling && record.Level < slog.LevelWarn {
		key := strconv.Itoa(int(record.Level)) + "\x00" +
			strconv.FormatUint(uint64(record.PC), 10) + "\x00" + module + "\x00" + record.Message
		if !h.limiter.Allow(key, time.Minute) {
			return nil
		}
	}
	return h.next.Handle(ctx, record)
}

func (h *RateLimitedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	module, polling := h.module, h.polling
	for _, attr := range attrs {
		if attr.Key == "module" { module = attr.Value.String() }
		if attr.Key == "polling" && attr.Value.Kind() == slog.KindBool && attr.Value.Bool() { polling = true }
	}
	return &RateLimitedHandler{next: h.next.WithAttrs(attrs), limiter: h.limiter, module: module, polling: polling}
}

func (h *RateLimitedHandler) WithGroup(name string) slog.Handler {
	return &RateLimitedHandler{next: h.next.WithGroup(name), limiter: h.limiter, module: h.module, polling: h.polling}
}
