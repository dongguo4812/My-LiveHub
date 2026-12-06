package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestModuleLoggerUsesSharedJSONHandlerAndModuleContext(t *testing.T) {
	var output bytes.Buffer
	handler := NewHandler(&output, slog.LevelDebug)
	logger := NewModuleLogger(handler, "music")
	logger.Info("play started", "track", "test")
	logger.Debug("debug details", "state", "ready")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 { t.Fatalf("expected two JSON records, got %d: %s", len(lines), output.String()) }
	for _, line := range lines {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil { t.Fatalf("invalid JSON log record: %v: %s", err, line) }
		if record["module"] != "music" { t.Fatalf("module context missing: %#v", record) }
	}
}

func TestPollingLoggerLimitsOnlyInfoAndDebug(t *testing.T) {
	var output bytes.Buffer
	logger := NewModuleLogger(NewHandler(&output, slog.LevelDebug), "tft").Polling()
	logger.Info("poll status")
	logger.Info("poll status")
	logger.Warn("poll warning")
	logger.Warn("poll warning")
	logger.Error("poll error")
	logger.Error("poll error")
	if got := strings.Count(output.String(), "poll status"); got != 1 { t.Fatalf("polling info should be limited once, got %d", got) }
	if got := strings.Count(output.String(), "poll warning"); got != 2 { t.Fatalf("warnings must all be kept, got %d", got) }
	if got := strings.Count(output.String(), "poll error"); got != 2 { t.Fatalf("errors must all be kept, got %d", got) }
}

func TestLegacyWriterUsesSameStructuredHandler(t *testing.T) {
	var output bytes.Buffer
	writer := NewWriter(NewHandler(&output, slog.LevelDebug), "updater", slog.LevelInfo)
	if _, err := writer.Write([]byte("download started\n")); err != nil { t.Fatal(err) }
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil { t.Fatalf("invalid JSON record: %v", err) }
	if record["module"] != "updater" || record["msg"] != "download started" { t.Fatalf("unexpected structured record: %#v", record) }
}
