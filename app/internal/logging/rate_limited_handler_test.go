package logging

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRateLimitedHandlerSuppressesRepeatedDebugButKeepsWarnings(t *testing.T) {
	var output bytes.Buffer
	limiter := newRateLimiter(func() time.Time { return time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local) })
	handler := &RateLimitedHandler{
		next: slog.NewTextHandler(&output, &slog.HandlerOptions{}),
		limiter: limiter,
	}
	record := slog.NewRecord(time.Now(), slog.LevelDebug, "handleWindowMessage: Looking for window", 123)
	record.AddAttrs(slog.Int("windowId", 1), slog.String("availableIDs", "[1 2]"))
	if err := handler.Handle(context.Background(), record); err != nil { t.Fatal(err) }
	record2 := slog.NewRecord(time.Now(), slog.LevelDebug, "handleWindowMessage: Looking for window", 123)
	record2.AddAttrs(slog.Int("windowId", 1), slog.String("availableIDs", "[2 1]"))
	if err := handler.Handle(context.Background(), record2); err != nil { t.Fatal(err) }
	if got := strings.Count(output.String(), "Looking for window"); got != 1 {
		t.Fatalf("expected one DEBUG record, got %d: %s", got, output.String())
	}

	warning := slog.NewRecord(time.Now(), slog.LevelWarn, "window lookup failed", 123)
	if err := handler.Handle(context.Background(), warning); err != nil { t.Fatal(err) }
	if err := handler.Handle(context.Background(), warning); err != nil { t.Fatal(err) }
	if got := strings.Count(output.String(), "window lookup failed"); got != 2 {
		t.Fatalf("expected both WARN records, got %d: %s", got, output.String())
	}
}

func TestRateLimitedHandlerSharesLimiterAcrossDerivedHandlers(t *testing.T) {
	var output bytes.Buffer
	handler := NewRateLimitedHandler(slog.NewTextHandler(&output, nil))
	first := handler.WithAttrs([]slog.Attr{slog.String("module", "主程序")})
	second := handler.WithGroup("runtime")
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "same status", 456)
	if err := first.Handle(context.Background(), record); err != nil { t.Fatal(err) }
	if err := second.Handle(context.Background(), record); err != nil { t.Fatal(err) }
	if got := strings.Count(output.String(), "same status"); got != 1 {
		t.Fatalf("expected derived handlers to share limiter, got %d", got)
	}
}
