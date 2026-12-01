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
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(eventPath); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(eventPath); !os.IsNotExist(err) {
		t.Fatalf("processed event file should be removed after delivery, stat error = %v", err)
	}
}

func TestScreenshotSelectorRetainsEventsWhenQueueIsFull(t *testing.T) {
	eventDir := t.TempDir()
	capturePath := filepath.Join(t.TempDir(), "GameShot_full.png")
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
	service.events <- "already-queued"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.watchEvents(ctx)

	// The full queue must not acknowledge (delete) the disk-backed event.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(eventPath); err == nil {
			time.Sleep(120 * time.Millisecond)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(eventPath); err != nil {
		t.Fatalf("event file was lost while queue was full: %v", err)
	}

	if got := <-service.Events(); got != "already-queued" {
		t.Fatalf("queued event = %q, want already-queued", got)
	}
	select {
	case got := <-service.Events():
		if got != capturePath {
			t.Fatalf("capture path = %q, want %q", got, capturePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("retained capture event was not delivered after queue space became available")
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(eventPath); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(eventPath); !os.IsNotExist(err) {
		t.Fatalf("delivered event file should be removed after acknowledgement, stat error = %v", err)
	}
}
