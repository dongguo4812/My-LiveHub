package tft

import "testing"

func TestIsTFTGameflowEndTransition(t *testing.T) {
	sources := []string{"InProgress", "Reconnect", "WaitingForStats"}
	ends := []string{"PreEndOfGame", "EndOfGame"}
	for _, source := range sources {
		for _, end := range ends {
			if !isTFTGameflowEndTransition(source, end) {
				t.Errorf("expected %q -> %q to trigger post-game sync", source, end)
			}
		}
	}
	invalid := [][2]string{
		{"", "PreEndOfGame"},
		{"Lobby", "EndOfGame"},
		{"InProgress", "None"},
		{"EndOfGame", "None"},
		{"PreEndOfGame", "EndOfGame"},
	}
	for _, transition := range invalid {
		if isTFTGameflowEndTransition(transition[0], transition[1]) {
			t.Errorf("unexpected post-game trigger for %q -> %q", transition[0], transition[1])
		}
	}
}

func TestHasNewTFTMatch(t *testing.T) {
	known := map[string]struct{}{"old-match": {}}
	if hasNewTFTMatch([]TFTHistorySnapshot{{Matches: []TFTMatchRecord{{MatchID: "old-match"}}}}, known) {
		t.Fatal("existing gameId must not count as a new match")
	}
	if !hasNewTFTMatch([]TFTHistorySnapshot{{Matches: []TFTMatchRecord{{MatchID: "new-match"}}}}, known) {
		t.Fatal("new gameId should confirm the completed match")
	}
	if hasNewTFTMatch([]TFTHistorySnapshot{{Matches: []TFTMatchRecord{{Placement: 1}}}}, known) {
		t.Fatal("record without gameId must not confirm the completed match")
	}
}
