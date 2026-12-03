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

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
)

func TestHexClientVersionRecordPersistsOnlySuccessfulVersion(t *testing.T) {
	cacheDir := t.TempDir()
	runtime := &HexRuntime{cacheDir: cacheDir}
	version, err := runtime.readSuccessfulClientVersion()
	if err != nil || version != "" {
		t.Fatalf("initial version = %q, err = %v; want empty version", version, err)
	}
	if err := runtime.writeSuccessfulClientVersion("26.23.1"); err != nil {
		t.Fatalf("persist successful client version: %v", err)
	}
	version, err = runtime.readSuccessfulClientVersion()
	if err != nil || version != "26.23.1" {
		t.Fatalf("persisted version = %q, err = %v; want 26.23.1", version, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "client_version.json")); err != nil {
		t.Fatalf("client version record was not stored in cache: %v", err)
	}
}

func TestHexClientVersionRecordRejectsCorruptData(t *testing.T) {
	cacheDir := t.TempDir()
	runtime := &HexRuntime{cacheDir: cacheDir}
	if err := os.WriteFile(runtime.clientVersionPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.readSuccessfulClientVersion(); err == nil {
		t.Fatal("corrupt client version record was accepted")
	}
}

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

func TestHexRuntimeWithStoragePathsSeparatesWritableDirectories(t *testing.T) {
	root := t.TempDir()
	resourceDir := filepath.Join(root, "internal", "lolhex")
	if err := os.MkdirAll(resourceDir, 0o700); err != nil { t.Fatal(err) }
	configDir := filepath.Join(root, "config", "local")
	configPath := filepath.Join(configDir, "lol_hex_display.json")
	barConfigPath := filepath.Join(configDir, "lol_hex_bar.json")
	dataDir := filepath.Join(root, "data", "lolhex")
	cacheDir := filepath.Join(root, "cache", "lolhex")
	logDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil { t.Fatal(err) }
	importsDir := filepath.Join(root, "imports", "lolhex")
	client := &fakeMatchHistoryLCU{snapshot: lcu.Snapshot{Available: false}, phase: "None"}
	screenshot := fakeHexScreenshot{events: make(chan string, 1), running: true}

	runtime, err := NewHexRuntimeWithStoragePaths(resourceDir, configPath, barConfigPath, dataDir, cacheDir, logDir, importsDir, client, &fakeSharedOCR{}, screenshot, nil)
	if err != nil { t.Fatalf("construct Hex runtime with centralized paths: %v", err) }
	defer runtime.CloseUnstarted()

	expectedScreenshotDir := filepath.Join(importsDir, "screenshots", "inbox")
	if runtime.cacheDir != cacheDir || runtime.screenshotDir != expectedScreenshotDir {
		t.Fatalf("Hex runtime storage roots were not resolved: cache=%q screenshots=%q", runtime.cacheDir, runtime.screenshotDir)
	}
	if runtime.matchHistory == nil || runtime.matchHistory.store.configPath != barConfigPath {
		t.Fatalf("Hex display configuration is not stored in config/local: %#v", runtime.matchHistory)
	}
	for _, dir := range []string{dataDir, cacheDir, logDir, expectedScreenshotDir} {
		info, err := os.Stat(dir)
		if err != nil { t.Fatalf("expected Hex storage directory %q: %v", dir, err) }
		if !info.IsDir() { t.Fatalf("Hex storage path %q is not a directory", dir) }
	}
	if _, err := runtime.matchHistory.store.SaveConfig(DefaultBarConfig()); err != nil { t.Fatalf("save Hex bar config to config/local: %v", err) }
	if _, err := os.Stat(barConfigPath); err != nil { t.Fatalf("Hex bar config was not written to config/local: %v", err) }
	for _, legacy := range []string{"data", "cache", "logs", "screenshots"} {
		if _, err := os.Stat(filepath.Join(resourceDir, legacy)); !os.IsNotExist(err) { t.Fatalf("Hex wrote into source resources at %q: %v", legacy, err) }
	}
}
