package desktop

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestWriteFrontendLogRateLimitsOnlyNormalRepeatedMessages(t *testing.T) {
	var output bytes.Buffer
	oldWriter := log.Writer()
	oldFlags := log.Flags()
	oldPrefix := log.Prefix()
	log.SetOutput(&output)
	log.SetFlags(0)
	log.SetPrefix("")
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
		log.SetPrefix(oldPrefix)
	})

	service := NewMonitorServiceWithPlatformManager(t.TempDir(), nil)
	service.WriteFrontendLog("INFO", "same normal message")
	service.WriteFrontendLog("INFO", "same normal message")
	service.WriteFrontendLog("DEBUG", "same debug message")
	service.WriteFrontendLog("DEBUG", "same debug message")
	service.WriteFrontendLog("WARN", "same warning")
	service.WriteFrontendLog("WARN", "same warning")
	service.WriteFrontendLog("ERROR", "same error")
	service.WriteFrontendLog("ERROR", "same error")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected 6 lines (one INFO, one DEBUG, two WARN, two ERROR), got %d: %q", len(lines), lines)
	}
	if strings.Count(output.String(), "same normal message") != 1 {
		t.Fatalf("duplicate INFO message was not suppressed: %q", output.String())
	}
	if strings.Count(output.String(), "same debug message") != 1 {
		t.Fatalf("duplicate DEBUG message was not suppressed: %q", output.String())
	}
	if strings.Count(output.String(), "same warning") != 2 {
		t.Fatalf("WARN messages must never be suppressed: %q", output.String())
	}
	if strings.Count(output.String(), "same error") != 2 {
		t.Fatalf("ERROR messages must never be suppressed: %q", output.String())
	}
}
