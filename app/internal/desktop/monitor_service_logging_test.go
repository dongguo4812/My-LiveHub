package desktop

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

func TestWriteFrontendLogPreservesEveryFrontendRecord(t *testing.T) {
	var output bytes.Buffer

	service := NewMonitorServiceWithPlatformManager(t.TempDir(), nil)
	ConfigureMonitorServiceLogger(service, logging.NewModuleLogger(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}), "frontend"))
	service.WriteFrontendLog("INFO", "same normal message")
	service.WriteFrontendLog("INFO", "same normal message")
	service.WriteFrontendLog("DEBUG", "same debug message")
	service.WriteFrontendLog("DEBUG", "same debug message")
	service.WriteFrontendLog("WARN", "same warning")
	service.WriteFrontendLog("WARN", "same warning")
	service.WriteFrontendLog("ERROR", "same error")
	service.WriteFrontendLog("ERROR", "same error")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 8 {
		t.Fatalf("expected all 8 frontend records to be preserved, got %d: %q", len(lines), lines)
	}
	if strings.Count(output.String(), "same normal message") != 2 {
		t.Fatalf("INFO operation records were dropped: %q", output.String())
	}
	if strings.Count(output.String(), "same debug message") != 2 {
		t.Fatalf("DEBUG operation records were dropped: %q", output.String())
	}
	if strings.Count(output.String(), "same warning") != 2 {
		t.Fatalf("WARN messages must never be suppressed: %q", output.String())
	}
	if strings.Count(output.String(), "same error") != 2 {
		t.Fatalf("ERROR messages must never be suppressed: %q", output.String())
	}
}

func TestParseMonitorLogLinePreservesStructuredMetadata(t *testing.T) {
	line := `{"time":"2026-12-06T20:30:00+08:00","level":"DEBUG","msg":"heartbeat snapshot","module":"monitor","polling":true}`
	entry, ok := parseMonitorLogLine(line)
	if !ok {
		t.Fatal("expected JSON log line to parse")
	}
	if entry.Level != "DEBUG" || entry.Module != "monitor" || entry.Message != "heartbeat snapshot" || !entry.Polling {
		t.Fatalf("structured metadata was not preserved: %#v", entry)
	}
}

func TestParseMonitorLogLineKeepsLegacyTextCompatibility(t *testing.T) {
	entry, ok := parseMonitorLogLine(`time=2026-12-06T20:30:00+08:00 level=ERROR msg="legacy failure" module=core`)
	if !ok || entry.Level != "ERROR" {
		t.Fatalf("legacy text log was not parsed: %#v, ok=%t", entry, ok)
	}
}
