package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeMonitorTestLog(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(joinMonitorTestLines(lines)), 0o600); err != nil {
		t.Fatalf("write log file: %v", err)
	}
}

func joinMonitorTestLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	result := ""
	for _, line := range lines {
		result += line + "\n"
	}
	return result
}

func TestGetLogsByDateReturnsNewestFirstAcrossRotations(t *testing.T) {
	dir := t.TempDir()
	writeMonitorTestLog(t, filepath.Join(dir, "my-livehub-2026-11-15.log.1"),
		"2026/11/15 08:00:00.000000 older-rotation-first",
		"2026/11/15 08:01:00.000000 older-rotation-second",
	)
	writeMonitorTestLog(t, filepath.Join(dir, "my-livehub-2026-11-15.log"),
		"2026/11/15 08:02:00.000000 active-first",
		"2026/11/15 08:03:00.000000 active-latest",
	)

	entries := NewMonitorService(dir).GetLogsByDate("2026-11-15")
	want := []string{"active-latest", "active-first", "older-rotation-second", "older-rotation-first"}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d: %#v", len(entries), len(want), entries)
	}
	for i, message := range want {
		if entries[i].Message != message {
			t.Errorf("entry %d = %q, want %q", i, entries[i].Message, message)
		}
	}
}

func TestGetRecentLogsReturnsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	writeMonitorTestLog(t, filepath.Join(dir, "my-livehub-2026-11-14.log"),
		"2026/11/14 23:58:00.000000 previous-day-latest",
	)
	writeMonitorTestLog(t, filepath.Join(dir, "my-livehub-2026-11-15.log.1"),
		"2026/11/15 08:00:00.000000 rotated-older",
	)
	writeMonitorTestLog(t, filepath.Join(dir, "my-livehub-2026-11-15.log"),
		"2026/11/15 08:01:00.000000 active-older",
		"2026/11/15 08:02:00.000000 active-latest",
	)

	entries := NewMonitorService(dir).GetRecentLogs(10)
	want := []string{"active-latest", "active-older", "rotated-older", "previous-day-latest"}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d: %#v", len(entries), len(want), entries)
	}
	for i, message := range want {
		if entries[i].Message != message {
			t.Errorf("entry %d = %q, want %q", i, entries[i].Message, message)
		}
	}
}

func TestGetLogsByDateReadsOnlySharedApplicationLog(t *testing.T) {
	mainDir, moduleDir := t.TempDir(), t.TempDir()
	writeMonitorTestLog(t, filepath.Join(mainDir, "my-livehub-2026-11-15.log"), "2026/11/15 08:00:00.000000 [TFT] main-log")
	writeMonitorTestLog(t, filepath.Join(moduleDir, "my-livehub-2026-11-15.log"), "2026/11/15 08:05:00.000000 [LOL Hex] separate-module-log")
	writeMonitorTestLog(t, filepath.Join(moduleDir, "2026-11-15.log"), "2026-11-15 08:10:00 [WARNING] legacy-extension-log")
	service := NewMonitorService(mainDir, moduleDir)
	dates := service.GetLogDates()
	if len(dates) != 1 || dates[0] != "2026-11-15" { t.Fatalf("dates = %#v", dates) }
	entries := service.GetLogsByDate("2026-11-15")
	if len(entries) != 1 || !strings.Contains(entries[0].Message, "[TFT] main-log") { t.Fatalf("entries = %#v; module logs must be ignored", entries) }
	recent := service.GetRecentLogs(10)
	if len(recent) != 1 || recent[0].Time != entries[0].Time { t.Fatalf("recent logs = %#v", recent) }
}


func TestRecordFrontendHeartbeatUpdatesSnapshot(t *testing.T) {
	service := NewMonitorService(t.TempDir())
	before := service.GetFrontendHeartbeatSnapshot()
	if !before.LastSeenAt.IsZero() || before.Stale {
		t.Fatalf("initial heartbeat snapshot = %#v, want empty and healthy", before)
	}

	service.RecordFrontendHeartbeat()
	first := service.GetFrontendHeartbeatSnapshot()
	if first.LastSeenAt.IsZero() || first.Stale {
		t.Fatalf("recorded heartbeat snapshot = %#v, want timestamp and healthy state", first)
	}

	service.mu.Lock()
	service.frontendHeartbeatStale = true
	service.mu.Unlock()
	service.RecordFrontendHeartbeat()
	recovered := service.GetFrontendHeartbeatSnapshot()
	if recovered.Stale || recovered.LastSeenAt.IsZero() || recovered.LastSeenAt.Before(first.LastSeenAt) {
		t.Fatalf("recovered heartbeat snapshot = %#v, want a non-zero, non-decreasing timestamp and healthy state", recovered)
	}
}


func TestSetFrontendMonitoringSuspendedResetsWatchdogGracePeriod(t *testing.T) {
	service := NewMonitorService(t.TempDir())
	service.startedAt = time.Now().Add(-time.Hour)

	service.SetFrontendMonitoringSuspended(true)
	service.mu.Lock()
	if !service.frontendMonitoringSuspended {
		service.mu.Unlock()
		t.Fatal("frontend monitoring was not suspended")
	}
	service.mu.Unlock()

	service.SetFrontendMonitoringSuspended(false)
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.frontendMonitoringSuspended {
		t.Fatal("frontend monitoring remained suspended")
	}
	if time.Since(service.startedAt) > time.Second {
		t.Fatalf("watchdog grace period was not reset; startedAt=%s", service.startedAt)
	}
}

func TestParseMonitorLogLineUsesSeverityHeaderNotMessageContents(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "debug binding result contains error words",
			line: `time=2026-12-05T21:32:13.956+08:00 level=DEBUG msg="Binding call complete:" method=MonitorService.GetLogsByDate result="failed error fatal"`,
			want: "DEBUG",
		},
		{
			name: "info message describes an error",
			line: `time=2026-12-05T21:32:13.956+08:00 level=INFO msg="last error was recovered"`,
			want: "INFO",
		},
		{
			name: "explicit error header",
			line: `time=2026-12-05T21:32:13.956+08:00 level=ERROR msg="request failed"`,
			want: "ERROR",
		},
		{
			name: "legacy bracketed error header",
			line: "2026/12/05 21:32:13.956000 [ERROR] request failed",
			want: "ERROR",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entry, ok := parseMonitorLogLine(test.line)
			if !ok {
				t.Fatal("expected log line to parse")
			}
			if entry.Level != test.want {
				t.Fatalf("level = %q, want %q; entry=%#v", entry.Level, test.want, entry)
			}
		})
	}
}
