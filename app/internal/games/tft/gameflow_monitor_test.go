package tft

import (
	"os"
	"path/filepath"
	"testing"\n\n\t"github.com/dongguo4812/My-LiveHub/app/internal/config"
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

func TestTFTModeFromQueueType(t *testing.T) {
	cases := map[string]string{
		"RANKED_TFT": config.TFTRankedModeSolo,
		"RANKED_TFT_DOUBLE_UP": config.TFTRankedModeDoubleUp,
		"NORMAL_TFT": config.TFTModeNormal,
		"unknown": "",
	}
	for queueType, want := range cases {
		if got := tftModeFromQueueType(queueType); got != want {
			t.Errorf("tftModeFromQueueType(%q) = %q, want %q", queueType, got, want)
		}
	}
}

func TestHasTFTMatchIDIsScopedToSnapshotMode(t *testing.T) {
	solo := TFTHistorySnapshot{Mode: config.TFTRankedModeSolo, Matches: []TFTMatchRecord{{MatchID: "solo-game"}}}
	normal := TFTHistorySnapshot{Mode: config.TFTModeNormal, Matches: []TFTMatchRecord{{MatchID: "normal-game"}}}
	if !hasTFTMatchID(solo, "solo-game") {
		t.Fatal("solo match should be found in solo snapshot")
	}
	if hasTFTMatchID(normal, "solo-game") {
		t.Fatal("a solo match must not be confirmed by normal-mode history")
	}
	if hasTFTMatchID(solo, "not-present") || hasTFTMatchID(solo, "") {
		t.Fatal("unrelated or empty gameId must not confirm a match")
	}
}
