package tft

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseTFTLogEvent(t *testing.T) {
	tests := []struct {
		line string
		want tftLogEvent
	}{
		{line: "Log: Entering LobbyState[ETFTLobbyState::EndOfGameSummary]", want: tftLogEvent{endOfGameSummary: true}},
		{line: "Log: Entering LobbyState[ETFTLobbyState::InGame]", want: tftLogEvent{enteredInGame: true}},
		{line: "Log: Exiting LobbyState[ETFTLobbyState::InGame]", want: tftLogEvent{}},
		{line: "Log: Entering LobbyState[ETFTLobbyState::EndOfGameInterstitial]", want: tftLogEvent{}},
	}
	for _, test := range tests {
		if got := parseTFTLogEvent(test.line); got != test.want {
			t.Errorf("parseTFTLogEvent(%q) = %#v, want %#v", test.line, got, test.want)
		}
	}
}

func TestTFTLogMonitorReadsOnlyNewLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TFT.log")
	if err := os.WriteFile(path, []byte("Entering LobbyState[ETFTLobbyState::EndOfGameSummary]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	monitor := newTFTLogMonitor(path)
	defer monitor.closeFile()
	if events, err := monitor.readEvents(); err != nil || len(events) != 1 || !events[0].endOfGameSummary {
		t.Fatalf("existing latest EndOfGameSummary must be recovered at startup: events=%#v err=%v", events, err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("Entering LobbyState[ETFTLobbyState::EndOfGameSummary]\n"); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	events, err := monitor.readEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !events[0].endOfGameSummary {
		t.Fatalf("expected one appended EndOfGameSummary event, got %#v", events)
	}
}

func TestTFTLogMonitorReadsNewFileAndRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "TFT.log")
	monitor := newTFTLogMonitor(path)
	defer monitor.closeFile()
	if err := os.WriteFile(path, []byte("Entering LobbyState[ETFTLobbyState::InGame]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	events, err := monitor.readEvents()
	if err != nil || len(events) != 1 || !events[0].enteredInGame {
		t.Fatalf("new log should be read from its beginning: events=%#v err=%v", events, err)
	}
	backup := filepath.Join(dir, "TFT-backup.log")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("Entering LobbyState[ETFTLobbyState::EndOfGameSummary]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	events, err = monitor.readEvents()
	if err != nil || len(events) != 1 || !events[0].endOfGameSummary {
		t.Fatalf("rotated log should be read from its beginning: events=%#v err=%v", events, err)
	}
}


func TestTFTLogMonitorDoesNotRecoverOldEndOfGameAfterNewInGame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TFT.log")
	content := "Entering LobbyState[ETFTLobbyState::EndOfGameSummary]\\nEntering LobbyState[ETFTLobbyState::InGame]\\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil { t.Fatal(err) }
	monitor := newTFTLogMonitor(path)
	defer monitor.closeFile()
	if events, err := monitor.readEvents(); err != nil || len(events) != 0 {
		t.Fatalf("a newer InGame transition must suppress stale end-of-game recovery: events=%#v err=%v", events, err)
	}
}
