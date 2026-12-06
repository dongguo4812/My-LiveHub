package logging

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRateLimitedHandlerLimitsOnlyExplicitPollingRecords(t *testing.T) {
	var output bytes.Buffer
	handler := NewRateLimitedHandler(slog.NewTextHandler(&output, nil))
	logger := slog.New(handler).With("module", "music")
	logger.Info("user clicked play", "track", "A")
	logger.Info("user clicked play", "track", "B")
	if got := strings.Count(output.String(), "user clicked play"); got != 2 {
		t.Fatalf("user actions must never be rate-limited; got %d: %s", got, output.String())
	}

	output.Reset()
	logger.Info("poll tick", "polling", true)
	logger.Info("poll tick", "polling", true)
	if got := strings.Count(output.String(), "poll tick"); got != 1 {
		t.Fatalf("identical polling records should be rate-limited; got %d: %s", got, output.String())
	}
}

func TestRateLimitedHandlerDoesNotLimitWarningsOrErrors(t *testing.T) {
	var output bytes.Buffer
	handler := NewRateLimitedHandler(slog.NewTextHandler(&output, nil))
	logger := slog.New(handler).With("module", "main")
	logger.Warn("poll failed", "polling", true)
	logger.Warn("poll failed", "polling", true)
	logger.Error("poll failed", "polling", true)
	logger.Error("poll failed", "polling", true)
	if got := strings.Count(output.String(), "poll failed"); got != 4 {
		t.Fatalf("warnings and errors must always be forwarded; got %d: %s", got, output.String())
	}
}

func TestRateLimitedHandlerSharesLimiterAcrossDerivedHandlers(t *testing.T) {
	var output bytes.Buffer
	limiter := newRateLimiter(func() time.Time { return time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local) })
	base := &RateLimitedHandler{next: slog.NewTextHandler(&output, nil), limiter: limiter}
	first := base.WithAttrs([]slog.Attr{slog.String("module", "main"), slog.Bool("polling", true)})
	second := base.WithAttrs([]slog.Attr{slog.String("module", "main"), slog.Bool("polling", true)}).WithGroup("runtime")
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "poll tick", 456)
	record.AddAttrs(slog.Bool("polling", true))
	if err := first.Handle(context.Background(), record); err != nil { t.Fatal(err) }
	if err := second.Handle(context.Background(), record); err != nil { t.Fatal(err) }
	if got := strings.Count(output.String(), "poll tick"); got != 1 {
		t.Fatalf("derived handlers should share the polling limiter, got %d", got)
	}
}
