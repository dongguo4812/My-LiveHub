package tft

import (
	"testing"
	"time"
)

func TestBuildTFTBatchSummaryUsesGapAndManualBoundary(t *testing.T) {
	base := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC).UnixMilli()
	minute := int64(time.Minute / time.Millisecond)
	matches := []TFTMatchRecord{
		{MatchID:"old-1", Placement:1, GameStartMS:base, DurationMS:30*minute},
		{MatchID:"old-2", Placement:3, GameStartMS:base+40*minute, DurationMS:30*minute},
		{MatchID:"new-1", Placement:2, GameStartMS:base+300*minute, DurationMS:30*minute},
		{MatchID:"new-2", Placement:4, GameStartMS:base+340*minute, DurationMS:30*minute},
	}
	summary := BuildTFTBatchSummary(matches, 0, 5, 100)
	if summary.CurrentBatchCount != 2 || summary.AveragePlacement != 3 {
		t.Fatalf("unexpected automatic batch summary: %#v", summary)
	}
	summary = BuildTFTBatchSummary(matches, base+320*minute, 1, 100)
	if summary.CurrentBatchCount != 1 || summary.AveragePlacement != 4 || len(summary.RecentMatches) != 1 || summary.RecentMatches[0].MatchID != "new-2" {
		t.Fatalf("unexpected manual batch summary: %#v", summary)
	}
	if summary.TotalMatchCount != 4 {
		t.Fatalf("manual batch must retain historical total, got %d", summary.TotalMatchCount)
	}
}

func TestBuildTFTBatchSummaryIgnoresInvalidAndUnknownTimeMatches(t *testing.T) {
	matches := []TFTMatchRecord{
		{MatchID:"valid", Placement:5, GameStartMS:1000},
		{MatchID:"invalid-placement", Placement:9, GameStartMS:2000},
		{MatchID:"unknown-time", Placement:1, GameStartMS:0},
	}
	summary := BuildTFTBatchSummary(matches, 0, 5, 100000)
	if summary.CurrentBatchCount != 1 || summary.AveragePlacement != 5 {
		t.Fatalf("unexpected summary with invalid matches: %#v", summary)
	}
}

func TestManualBatchBoundaryPersistsPerAccountAndMode(t *testing.T) {
	service := NewTFTHistoryService(nil, t.TempDir())
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	boundary, err := service.StartNewBatch("account-one", "solo", at)
	if err != nil { t.Fatal(err) }
	got, err := service.ManualBoundary("account-one", "solo")
	if err != nil { t.Fatal(err) }
	if got != boundary || got != at.UnixMilli() { t.Fatalf("manual boundary = %d, want %d", got, at.UnixMilli()) }
	otherMode, err := service.ManualBoundary("account-one", "double_up")
	if err != nil { t.Fatal(err) }
	otherAccount, err := service.ManualBoundary("account-two", "solo")
	if err != nil { t.Fatal(err) }
	if otherMode != 0 || otherAccount != 0 { t.Fatalf("manual boundary leaked across namespace: mode=%d account=%d", otherMode, otherAccount) }
}
