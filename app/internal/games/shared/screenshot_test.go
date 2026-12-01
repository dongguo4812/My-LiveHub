package shared

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestScreenshotSelectorForwardsHexCaptureEvents(t *testing.T) {
	eventDir := t.TempDir()
	capturePath := filepath.Join(t.TempDir(), "GameShot_test.png")
	if err := os.WriteFile(capturePath, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	eventPath := filepath.Join(eventDir, "capture.json")
	payload, err := json.Marshal(map[string]string{"path": capturePath})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventPath, payload, 0600); err != nil {
		t.Fatal(err)
	}

	service := &ScreenshotSelectorService{
		consumer: "hex",
		cmd:      &exec.Cmd{},
		eventDir: eventDir,
		events:   make(chan string, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.watchEvents(ctx)

	select {
	case got := <-service.Events():
		if got != capturePath {
			t.Fatalf("capture path = %q, want %q", got, capturePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Hex screenshot event")
	}
	if _, err := os.Stat(eventPath); !os.IsNotExist(err) {
		t.Fatalf("processed event file should be removed, stat error = %v", err)
	}
}
