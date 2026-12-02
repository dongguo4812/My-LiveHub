package tft

import (
	"context"
	"testing"
	"time"
)

func TestQueueModesKeepMatchmakingAndRankedSeparate(t *testing.T) {
	matches := []TFTMatchRecord{
		{MatchID: "match", QueueID: "match-queue", Placement: 2},
		{MatchID: "ranked", QueueID: "ranked-queue", Placement: 4},
		{MatchID: "double", QueueID: "double-queue", Placement: 1},
		{MatchID: "special", QueueID: "special-queue", Placement: 1},
	}
	resolve := func(_ context.Context, id string) (TFTQueueMetadata, error) {
		base := TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT"}
		switch id {
		case "match-queue":
			base.QueueType, base.Name = "NORMAL_TFT", "云顶之弈（匹配模式）"
		case "ranked-queue":
			base.QueueType, base.Name = "RANKED_TFT", "云顶之弈 (排位赛)"
		case "double-queue":
			base.QueueType, base.Name = "RANKED_TFT_DOUBLE_UP", "双人作战"
		case "special-queue":
			base.QueueType, base.Name = "RANKED_TFT_TURBO", "极速模式"
		default:
			t.Fatalf("unexpected queue %q", id)
		}
		return base, nil
	}

	tests := []struct {
		name string
		mode string
		want string
	}{
		{name: "normal matchmaking", mode: TFTQueueModeNormal, want: "match"},
		{name: "solo ranked", mode: TFTQueueModeSolo, want: "ranked"},
		{name: "double up ranked", mode: TFTQueueModeDoubleUp, want: "double"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filtered, err := filterTFTMatchesByQueueMode(context.Background(), matches, tt.mode, resolve)
			if err != nil {
				t.Fatal(err)
			}
			if len(filtered) != 1 || filtered[0].MatchID != tt.want {
				t.Fatalf("mode %q should include only %q, got %#v", tt.mode, tt.want, filtered)
			}
		})
	}
}
func TestStartNewBatchClearsPreviousMatchesAndPreservesRank(t *testing.T) {
	service := NewTFTHistoryService(nil, t.TempDir())
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	stored := tftStoredHistory{Version:1, Mode:"solo", RankStatus:TFTRankStatusRanked, Ranked:TFTRankedQueue{QueueType:"RANKED_TFT", Tier:"GOLD"}, Matches:[]TFTMatchRecord{{MatchID:"old", Placement:3, GameStartMS:at.Add(-time.Hour).UnixMilli()}}}
	if err := service.save("account", stored); err != nil { t.Fatal(err) }
	if _, err := service.StartNewBatch("account", "solo", at); err != nil { t.Fatal(err) }
	snapshot, err := service.Snapshot("account", "solo")
	if err != nil { t.Fatal(err) }
	if len(snapshot.Matches) != 0 { t.Fatalf("old matches remain after new batch: %#v", snapshot.Matches) }
	if snapshot.RankStatus != TFTRankStatusRanked || snapshot.Ranked.Tier != "GOLD" { t.Fatalf("rank data should be preserved: %#v", snapshot) }
}
