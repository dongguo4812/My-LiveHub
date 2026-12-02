package lolhex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/lcu"
)

func TestHexRuntimeCriticalFailureCancelsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runtime := &HexRuntime{
		cancel: cancel,
		status: HexRuntimeStatus{Running: true},
	}
	runtime.setRuntimeError(errors.New("shared screenshot selector exited"))
	select {
	case <-ctx.Done():
	default:
		t.Fatal("critical runtime failure did not cancel background workers")
	}
	status := runtime.Status()
	if status.Running || status.Error == "" {
		t.Fatalf("unexpected runtime status after critical failure: %+v", status)
	}
}

func TestHexRuntimeStartsAndStopsWithSharedServices(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	config := DefaultHexConfig()
	config.Port = port
	configBytes, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "lol_hex_display.json")
	if err := os.WriteFile(configPath, configBytes, 0600); err != nil {
		t.Fatal(err)
	}
	client := &fakeMatchHistoryLCU{snapshot: lcu.Snapshot{Available: false}, phase: "None"}
	screenshot := fakeHexScreenshot{events: make(chan string, 1), running: true}
	runtime, err := NewHexRuntime(root, configPath, client, &fakeSharedOCR{}, screenshot, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	runtime.assets.client = &http.Client{Transport: assetRoundTripper(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("offline test asset source")
	})}

	if err := runtime.Start(context.Background()); err != nil {
		t.Fatalf("start Go Hex runtime: %v", err)
	}
	status := runtime.Status()
	if !status.Running || status.Port != port {
		t.Fatalf("runtime did not report its active HTTP listener: %+v", status)
	}
	response, err := http.Get(status.BaseURL + "/api/health")
	if err != nil {
		t.Fatalf("Go Hex health endpoint unavailable after startup: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want %d", response.StatusCode, http.StatusOK)
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopCancel()
	if err := runtime.Stop(stopCtx); err != nil {
		t.Fatalf("stop Go Hex runtime: %v", err)
	}
	if runtime.Status().Running {
		t.Fatalf("runtime still reports running after stop: %+v", runtime.Status())
	}
	if _, err := http.Get(status.BaseURL + "/api/health"); err == nil {
		t.Fatal("Go Hex HTTP listener remained available after stop")
	}
}
