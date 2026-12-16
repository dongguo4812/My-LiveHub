package tft

import (
	"testing"
	"time"
)

func TestBuildTFTBatchSummaryUsesRollingWindowAndManualBoundary(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	base := now.UnixMilli()
	minute := int64(time.Minute / time.Millisecond)
	matches := []TFTMatchRecord{
		{MatchID: "too-old", Placement: 1, GameStartMS: base - 121*minute},
		{MatchID: "window-edge", Placement: 2, GameStartMS: base - 100*minute},
		{MatchID: "recent-1", Placement: 4, GameStartMS: base - 60*minute},
		{MatchID: "recent-2", Placement: 6, GameStartMS: base - 10*minute},
		{MatchID: "future", Placement: 8, GameStartMS: base + minute},
	}

	summary := BuildTFTBatchSummaryAt(matches, 0, 5, 100, now)
	if summary.CurrentBatchCount != 3 || summary.AveragePlacement != 4 {
		t.Fatalf("unexpected rolling-window summary: %#v", summary)
	}
	if summary.CurrentBatchStartedAt != base-100*minute {
		t.Fatalf("oldest included match = %d, want %d", summary.CurrentBatchStartedAt, base-100*minute)
	}
	if len(summary.RecentMatches) != 3 || summary.RecentMatches[0].MatchID != "recent-2" || summary.RecentMatches[2].MatchID != "window-edge" {
		t.Fatalf("unexpected recent matches: %#v", summary.RecentMatches)
	}
	if summary.TotalMatchCount != len(matches) {
		t.Fatalf("historical total should remain unchanged, got %d", summary.TotalMatchCount)
	}

	summary = BuildTFTBatchSummaryAt(matches, base-30*minute, 1, 100, now)
	if summary.CurrentBatchCount != 2 || summary.AveragePlacement != 5 || len(summary.RecentMatches) != 1 || summary.RecentMatches[0].MatchID != "recent-2" {
		t.Fatalf("unexpected manual-boundary summary: %#v", summary)
	}
}

func TestBuildTFTBatchSummaryIgnoresInvalidAndUnknownTimeMatches(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	matches := []TFTMatchRecord{
		{MatchID: "valid", Placement: 5, GameStartMS: now.Add(-time.Minute).UnixMilli()},
		{MatchID: "invalid-placement", Placement: 9, GameStartMS: now.Add(-2 * time.Minute).UnixMilli()},
		{MatchID: "unknown-time", Placement: 1, GameStartMS: 0},
	}
	summary := BuildTFTBatchSummaryAt(matches, 0, 5, 100, now)
	if summary.CurrentBatchCount != 1 || summary.AveragePlacement != 5 {
		t.Fatalf("unexpected summary with invalid matches: %#v", summary)
	}
}

func TestManualBatchBoundaryPersistsPerAccountAndMode(t *testing.T) {
	service := NewTFTHistoryService(nil, t.TempDir())
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	boundary, err := service.StartNewBatch("account-one", "solo", at)
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.ManualBoundary("account-one", "solo")
	if err != nil {
		t.Fatal(err)
	}
	if got != boundary || got != at.UnixMilli() {
		t.Fatalf("manual boundary = %d, want %d", got, at.UnixMilli())
	}
	otherMode, err := service.ManualBoundary("account-one", "double_up")
	if err != nil {
		t.Fatal(err)
	}
	otherAccount, err := service.ManualBoundary("account-two", "solo")
	if err != nil {
		t.Fatal(err)
	}
	if otherMode != 0 || otherAccount != 0 {
		t.Fatalf("manual boundary leaked across namespace: mode=%d account=%d", otherMode, otherAccount)
	}
}
