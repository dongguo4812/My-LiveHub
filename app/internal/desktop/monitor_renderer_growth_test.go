package desktop

import (
	"testing"
	"time"
)

func TestRendererMemoryGrowthRequiresSustainedPerPIDIncrease(t *testing.T) {
	s := &MonitorService{}
	start := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	var got []RendererMemoryGrowthSnapshot
	for i := 0; i < 8; i++ {
		got = s.observeRendererMemoryGrowth([]WebView2ProcessSnapshot{
			{PID: 101, ParentPID: 1, ProcessType: "renderer", PrivateBytes: (100 << 20) + uint64(i)*(5 << 20)},
			{PID: 202, ParentPID: 1, ProcessType: "renderer", PrivateBytes: 200 << 20},
			{PID: 303, ParentPID: 1, ProcessType: "gpu-process", PrivateBytes: 900 << 20},
		}, start.Add(time.Duration(i)*5*time.Second))
	}
	if len(got) != 2 {
		t.Fatalf("expected only renderer processes, got %d", len(got))
	}
	if !got[0].Sustained || got[0].PID != 101 {
		t.Fatalf("expected PID 101 to be sustained, got %+v", got[0])
	}
	if got[1].Sustained || got[1].PID != 202 {
		t.Fatalf("flat renderer must not be sustained: %+v", got[1])
	}
	if got[0].NetGrowthBytes < 32<<20 {
		t.Fatalf("expected at least 32 MiB episode growth, got %d", got[0].NetGrowthBytes)
	}
	if got[0].InitialPrivateBytes != 100<<20 || got[0].GrowthSinceStartBytes != 35<<20 {
		t.Fatalf("initial baseline must remain fixed: %+v", got[0])
	}
}

func TestRendererMemoryGrowthResetsPositiveStreakAfterDecrease(t *testing.T) {
	s := &MonitorService{}
	start := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	values := []uint64{100, 105, 110, 115, 120, 125, 130, 120, 125, 130, 135, 140, 145}
	var got []RendererMemoryGrowthSnapshot
	for i, value := range values {
		got = s.observeRendererMemoryGrowth([]WebView2ProcessSnapshot{
			{PID: 101, ProcessType: "renderer", PrivateBytes: value << 20},
		}, start.Add(time.Duration(i)*5*time.Second))
	}
	if got[0].Sustained {
		t.Fatalf("growth before a drop must not remain a continuous streak: %+v", got[0])
	}
	if got[0].PositiveDeltaStreak != 5 {
		t.Fatalf("expected five consecutive increases after the decrease, got %d", got[0].PositiveDeltaStreak)
	}
	if got[0].InitialPrivateBytes != 100<<20 || got[0].GrowthSinceStartBytes != 45<<20 {
		t.Fatalf("decrease must not reset session baseline: %+v", got[0])
	}
}
