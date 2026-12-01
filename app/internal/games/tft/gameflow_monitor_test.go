package tft

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadStableTFTEoGStats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TFTEoGStats.json")
	const puuid = "current-account"
	raw := `{"gameId":11524257324,"queueType":"RANKED_TFT","statsBlock":{"gameLengthSeconds":136,"setCoreName":"TFTSet18","players":[{"PUUID":"other-account","ffaStanding":1},{"PUUID":"current-account","ffaStanding":8}]}}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	stats, err := readStableTFTEoGStats(path, puuid)
	if err != nil {
		t.Fatalf("read stable TFT stats: %v", err)
	}
	if stats.GameID.String() != "11524257324" || stats.QueueType != "RANKED_TFT" || stats.Stats.GameLengthSeconds != 136 {
		t.Fatalf("unexpected TFT stats: %#v", stats)
	}
}

func TestReadStableTFTEoGStatsRequiresCurrentAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TFTEoGStats.json")
	raw := `{"gameId":11524257324,"statsBlock":{"gameLengthSeconds":136,"players":[{"PUUID":"another-account","ffaStanding":1}]}}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readStableTFTEoGStats(path, "current-account"); err == nil {
		t.Fatal("stats without current account PUUID must be rejected")
	}
}

func TestHasTFTMatchID(t *testing.T) {
	snapshots := []TFTHistorySnapshot{
		{Mode: "solo", Matches: []TFTMatchRecord{{MatchID: "older-match"}}},
		{Mode: "normal", Matches: []TFTMatchRecord{{MatchID: "current-match"}}},
	}
	if !hasTFTMatchID(snapshots, "current-match") {
		t.Fatal("the matching gameId should confirm the current match")
	}
	if hasTFTMatchID(snapshots, "not-present") {
		t.Fatal("an unrelated gameId must not confirm the current match")
	}
	if hasTFTMatchID(snapshots, "") {
		t.Fatal("an empty gameId must not confirm a match")
	}
}
