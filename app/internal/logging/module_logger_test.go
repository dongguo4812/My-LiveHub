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
		if _, exists := record["source"]; exists { t.Fatalf("call-site source metadata should be omitted: %#v", record) }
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

func TestProcessOutputWriterPreservesPythonLogLevels(t *testing.T) {
	var output bytes.Buffer
	writer := NewProcessOutputWriter(NewHandler(&output, slog.LevelDebug), "updater", slog.LevelInfo)
	if _, err := writer.Write([]byte("2026-12-07 10:00:00 ERROR updater download failed\n")); err != nil { t.Fatal(err) }
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil { t.Fatalf("invalid JSON record: %v", err) }
	if record["module"] != "updater" || record["level"] != "ERROR" || record["msg"] != "2026-12-07 10:00:00 ERROR updater download failed" { t.Fatalf("unexpected structured record: %#v", record) }
}

func TestHandlerLevelVarChangesDebugVisibilityAtRuntime(t *testing.T) {
	var output bytes.Buffer
	level := &slog.LevelVar{}
	level.Set(slog.LevelInfo)
	logger := NewModuleLogger(NewHandlerWithLeveler(&output, level), "core")

	logger.Debug("hidden by default")
	if strings.Contains(output.String(), "hidden by default") {
		t.Fatal("DEBUG record should be hidden while the default level is INFO")
	}
	logger.Info("visible info")
	level.Set(slog.LevelDebug)
	logger.Debug("visible after enabling")
	if !strings.Contains(output.String(), "visible info") || !strings.Contains(output.String(), "visible after enabling") {
		t.Fatalf("runtime level change did not take effect: %s", output.String())
	}
	level.Set(slog.LevelInfo)
	logger.Debug("hidden after disabling")
	if strings.Contains(output.String(), "hidden after disabling") {
		t.Fatalf("DEBUG record remained visible after disabling: %s", output.String())
	}
}

func TestStandardLogWriterStructuresWebView2Component(t *testing.T) {
	var output bytes.Buffer
	writer := NewStandardLogWriter(NewHandler(&output, slog.LevelDebug), "core", slog.LevelInfo)
	if _, err := writer.Write([]byte("[WebView2] Environment created successfully\n")); err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatalf("invalid JSON log record: %v: %s", err, output.String())
	}
	if _, exists := record["source"]; exists { t.Fatalf("call-site source metadata should be omitted: %#v", record) }
	if record["module"] != "core" || record["component"] != "WebView2" || record["msg"] != "Environment created successfully" {
		t.Fatalf("unexpected structured record: %#v", record)
	}
}
