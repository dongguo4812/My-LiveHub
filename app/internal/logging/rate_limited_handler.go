package logging

import (
	"context"
	"log/slog"
	"strconv"
	"time"
)

// RateLimitedHandler suppresses repeated DEBUG and INFO records from the same
// call site. WARN and ERROR records are always forwarded.
type RateLimitedHandler struct {
	next    slog.Handler
	limiter *RateLimiter
}

func NewRateLimitedHandler(next slog.Handler) *RateLimitedHandler {
	return &RateLimitedHandler{next: next, limiter: NewRateLimiter()}
}

func (h *RateLimitedHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *RateLimitedHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level < slog.LevelWarn {
		key := strconv.Itoa(int(record.Level)) + "\x00" +
			strconv.FormatUint(uint64(record.PC), 10) + "\x00" + record.Message
		if !h.limiter.Allow(key, time.Minute) {
			return nil
		}
	}
	return h.next.Handle(ctx, record)
}

func (h *RateLimitedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &RateLimitedHandler{next: h.next.WithAttrs(attrs), limiter: h.limiter}
}

func (h *RateLimitedHandler) WithGroup(name string) slog.Handler {
	return &RateLimitedHandler{next: h.next.WithGroup(name), limiter: h.limiter}
}
