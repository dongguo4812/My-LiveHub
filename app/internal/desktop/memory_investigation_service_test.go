package desktop

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestMemoryInvestigationTrendDetectsSustainedGrowth(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	start := time.Now()
	const megabyte = uint64(1024 * 1024)
	var latest MemoryInvestigationProcess
	for i := uint64(0); i < 10; i++ {
		processes := []MemoryInvestigationProcess{{
			PID: 42, ProcessKey: "42:created-at-1", PrivateBytes: 20*megabyte + i*megabyte,
		}}
		service.applyProcessTrendsLocked(processes, start.Add(time.Duration(i*2)*time.Second))
		latest = processes[0]
	}
	if latest.TrendStatus != "continuous_growth_candidate" {
		t.Fatalf("expected sustained growth candidate, got %q", latest.TrendStatus)
	}
	if latest.PrivateDeltaBytes != int64(9*megabyte) {
		t.Fatalf("expected baseline delta of 9 MB, got %d", latest.PrivateDeltaBytes)
	}
	if latest.PositiveGrowthSamples != 9 {
		t.Fatalf("expected 9 consecutive positive changes, got %d", latest.PositiveGrowthSamples)
	}
}

func TestMemoryInvestigationTrendDoesNotTreatSinglePeakAsContinuousGrowth(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	start := time.Now()
	const megabyte = uint64(1024 * 1024)
	values := []uint64{10, 10, 10, 20, 10, 10, 10, 10, 10, 10}
	var latest MemoryInvestigationProcess
	for i, value := range values {
		processes := []MemoryInvestigationProcess{{
			PID: 43, ProcessKey: "43:created-at-1", PrivateBytes: value * megabyte,
		}}
		service.applyProcessTrendsLocked(processes, start.Add(time.Duration(i*2)*time.Second))
		latest = processes[0]
	}
	if latest.TrendStatus != "stable_or_fluctuating" {
		t.Fatalf("single peak was incorrectly classified as sustained growth: %q", latest.TrendStatus)
	}
}

func TestMemoryInvestigationTrendSkipsUnverifiedProcessIdentity(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	processes := []MemoryInvestigationProcess{{PID: 89, ProcessKey: "89:unknown", PrivateBytes: 1234, StartTimeError: "access denied"}}
	service.applyProcessTrendsLocked(processes, time.Now())
	if processes[0].TrendStatus != "identity_unverified" || len(service.trends) != 0 {
		t.Fatalf("unverified PID lifetime was included in growth analysis: %#v", processes[0])
	}
}

func TestMemoryInvestigationTrendSkipsFailedMemorySamples(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	processes := []MemoryInvestigationProcess{{PID: 88, ProcessKey: "88:unknown", PrivateBytes: 0, MemoryError: "access denied"}}
	service.applyProcessTrendsLocked(processes, time.Now())
	if processes[0].TrendStatus != "sample_error" || len(service.trends) != 0 {
		t.Fatalf("failed memory sample was incorrectly included in growth analysis: %#v", processes[0])
	}
}

func TestMemoryInvestigationTrendSeparatesReusedPIDByProcessKey(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	now := time.Now()
	oldProcess := []MemoryInvestigationProcess{{PID: 77, ProcessKey: "77:old-start", PrivateBytes: 100}}
	newProcess := []MemoryInvestigationProcess{{PID: 77, ProcessKey: "77:new-start", PrivateBytes: 900}}
	service.applyProcessTrendsLocked(oldProcess, now)
	service.applyProcessTrendsLocked(newProcess, now.Add(2*time.Second))
	if newProcess[0].PrivateDeltaBytes != 0 || newProcess[0].InitialPrivateBytes != 900 {
		t.Fatalf("reused PID inherited the previous process baseline: %#v", newProcess[0])
	}
}


func TestMemoryInvestigationPauseResumeAndStop(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	if err := service.Start(); err != nil { t.Fatalf("start investigation: %v", err) }
	if err := service.Pause(); err != nil { t.Fatalf("pause investigation: %v", err) }
	if got := service.GetSnapshot().State; got != "paused" { t.Fatalf("expected paused state, got %q", got) }
	if err := service.Resume(); err != nil { t.Fatalf("resume investigation: %v", err) }
	if err := service.Stop(); err != nil { t.Fatalf("stop investigation: %v", err) }
	snapshot := service.GetSnapshot()
	if snapshot.State != "stopped" { t.Fatalf("expected stopped state, got %q", snapshot.State) }
	data, err := os.ReadFile(snapshot.OutputPath)
	if err != nil { t.Fatalf("read session output: %v", err) }
	for _, record := range []string{`"record_type":"session_start"`, `"record_type":"session_pause"`, `"record_type":"session_resume"`, `"record_type":"session_stop"`} {
		if !strings.Contains(string(data), record) { t.Errorf("session output is missing %s", record) }
	}
}
