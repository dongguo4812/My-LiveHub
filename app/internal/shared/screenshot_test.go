package shared

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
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

statusFile := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(statusFile, []byte(`{"state":"ready"}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ScreenshotSelectorService{
		consumer: "hex",
		cmd:      &exec.Cmd{},
		statusFile: statusFile,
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

	statusFile := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(statusFile, []byte(`{"state":"ready"}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ScreenshotSelectorService{
		consumer: "hex",
		statusFile: statusFile,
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


func TestScreenshotSelectorUsesWorkerStatusAfterElevatedLauncherExits(t *testing.T) {
	workDir := t.TempDir()
	statusFile := filepath.Join(workDir, "status.json")
	triggerFile := filepath.Join(workDir, "trigger")
	if err := os.WriteFile(statusFile, []byte(`{"state":"ready"}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ScreenshotSelectorService{
		statusFile: statusFile,
		triggerFile: triggerFile,
		events: make(chan string, 1),
	}

	if !service.IsRunning() {
		t.Fatal("ready worker must remain running after the UAC launcher process exits")
	}
	if err := service.Trigger(); err != nil {
		t.Fatalf("trigger ready elevated worker: %v", err)
	}
	if data, err := os.ReadFile(triggerFile); err != nil || string(data) != "capture" {
		t.Fatalf("trigger file = %q, err = %v", data, err)
	}
}

func TestScreenshotSelectorStopsElevatedWorkerAfterLauncherExits(t *testing.T) {
	workDir := t.TempDir()
	statusFile := filepath.Join(workDir, "status.json")
	stopFile := filepath.Join(workDir, "stop")
	if err := os.WriteFile(statusFile, []byte(`{"state":"ready"}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ScreenshotSelectorService{
		workDir: workDir,
		statusFile: statusFile,
		stopFile: stopFile,
		events: make(chan string, 1),
	}

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(stopFile); err == nil {
				_ = os.WriteFile(statusFile, []byte(`{"state":"stopped"}`), 0600)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := service.Stop(ctx); err != nil {
		t.Fatalf("stop elevated worker without a live launcher process: %v", err)
	}
	<-workerDone
	if _, err := os.Stat(workDir); !os.IsNotExist(err) {
		t.Fatalf("selector work directory was not cleaned up: %v", err)
	}
}

func TestScreenshotSelectorReturnsWorkerFailureAfterCleaningWorkDir(t *testing.T) {
	workDir := t.TempDir()
	statusFile := filepath.Join(workDir, "status.json")
	if err := os.WriteFile(statusFile, []byte(`{"state":"failed","message":"selector thread failed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ScreenshotSelectorService{
		workDir: workDir,
		statusFile: statusFile,
		stopFile: filepath.Join(workDir, "stop"),
		events: make(chan string, 1),
	}
	err := service.Stop(context.Background())
	if err == nil || !strings.Contains(err.Error(), "selector thread failed") {
		t.Fatalf("Stop error = %v, want worker failure", err)
	}
	if _, statErr := os.Stat(workDir); !os.IsNotExist(statErr) {
		t.Fatalf("work directory should be removed after worker exit, stat error = %v", statErr)
	}
}
