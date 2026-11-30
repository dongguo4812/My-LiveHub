package tft

import "testing"

func TestIsTFTGameflowActive(t *testing.T) {
	for _, phase := range []string{"GameStart", "InProgress", "WaitingForStats", "PreEndOfGame", "EndOfGame", "Reconnect"} {
		if !isTFTGameflowActive(phase) {
			t.Errorf("phase %q should be treated as an active game phase", phase)
		}
	}
	for _, phase := range []string{"None", "Lobby", "Matchmaking", "ReadyCheck", "ChampSelect", ""} {
		if isTFTGameflowActive(phase) {
			t.Errorf("phase %q should not be treated as an active game phase", phase)
		}
	}
}
