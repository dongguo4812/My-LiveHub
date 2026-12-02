package tft

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/games/shared"
)

func TestTFTModuleIsManuallyStarted(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig(), filepath.Join(t.TempDir(), "tft"))
	module := NewTFTModule(service)
	if module.StartOnApplicationLaunch() {
		t.Fatal("TFT must not start background work automatically")
	}
	if service.GetHealth().Status != "stopped" {
		t.Fatal("new TFT service must be stopped")
	}
}

func TestTFTModuleStartCreatesIndependentStorageAndStopCancelsRuntime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tft")
	service := NewTFTService(config.DefaultTFTConfig(), root)
	module := NewTFTModule(service)
	ctx, cancel := context.WithCancel(context.Background())

	if err := module.Start(ctx); err != nil {
		t.Fatal(err)
	}
	runtimeCtx, ok := service.runtimeContext()
	if !ok {
		t.Fatal("TFT runtime context should be active after Start")
	}
	if err := module.Start(ctx); err != nil {
		t.Fatalf("repeated Start should be safe: %v", err)
	}
	if got, active := service.runtimeContext(); !active || got != runtimeCtx {
		t.Fatal("repeated Start must not replace the active runtime")
	}
	for _, name := range []string{"data", "cache", "logs"} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("TFT %s directory was not created: %v", name, err)
		}
		if !info.IsDir() {
			t.Fatalf("TFT %s path is not a directory", name)
		}
	}
	health := service.GetHealth()
	if health.Status != "ready" || !health.DataDirectoryReady || !health.CacheDirectoryReady || !health.LogDirectoryReady {
		t.Fatalf("unexpected TFT health after Start: %+v", health)
	}
	if health.RankedMode != config.TFTRankedModeSolo {
		t.Fatalf("health ranked mode = %q", health.RankedMode)
	}

	// The RPC caller may return and cancel its own context; module resources
	// remain alive until the explicit Stop operation.
	cancel()
	if runtimeCtx.Err() != nil {
		t.Fatal("TFT runtime must not inherit the short-lived RPC context")
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtimeCtx.Err() == nil {
		t.Fatal("Stop must cancel the module-owned runtime context")
	}
	if service.GetHealth().Status != "stopped" {
		t.Fatalf("health status after Stop = %q", service.GetHealth().Status)
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatalf("repeated Stop should be safe: %v", err)
	}
}

func TestTFTModuleRejectsCancelledStartContext(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tft")
	service := NewTFTService(config.DefaultTFTConfig(), root)
	module := NewTFTModule(service)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := module.Start(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context cancellation", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("cancelled startup should not create storage: stat error = %v", err)
	}
	if service.GetHealth().Status != "failed" {
		t.Fatalf("health status = %q, want failed", service.GetHealth().Status)
	}
}

func TestTFTModuleSerializesConcurrentStartAndStop(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig(), filepath.Join(t.TempDir(), "tft"))
	module := NewTFTModule(service)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				_ = module.Start(context.Background())
			} else {
				_ = module.Stop(context.Background())
			}
		}(i)
	}
	wg.Wait()
	// A final pair establishes a deterministic terminal state after all races.
	if err := module.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := service.GetHealth().Status; got != "stopped" {
		t.Fatalf("final TFT health status = %q, want stopped", got)
	}
}

func TestTFTModuleHandlesMissingService(t *testing.T) {
	module := NewTFTModule(nil)
	if err := module.Start(context.Background()); err == nil {
		t.Fatal("expected missing service error")
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatalf("stopping an unavailable module should be safe: %v", err)
	}
}

type sharedServiceCounter struct { starts, stops int }
func (s *sharedServiceCounter) Start(context.Context) error { s.starts++; return nil }
func (s *sharedServiceCounter) Stop(context.Context) error { s.stops++; return nil }

func TestTFTModuleRequiresHexToReleaseExclusiveSharedServices(t *testing.T) {
	lcuService, ocrService := &sharedServiceCounter{}, &sharedServiceCounter{}
	manager, err := shared.NewManager(lcuService, ocrService)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Acquire(context.Background(), "hex"); err != nil {
		t.Fatal(err)
	}

	module := NewTFTModule(NewTFTService(config.DefaultTFTConfig(), filepath.Join(t.TempDir(), "tft")), manager)
	if err := module.Start(context.Background()); err == nil {
		t.Fatal("TFT must not start while Hex owns the shared LCU/OCR services")
	}
	if lcuService.starts != 1 || ocrService.starts != 1 {
		t.Fatalf("TFT unexpectedly restarted shared services while Hex was running: LCU=%d OCR=%d", lcuService.starts, ocrService.starts)
	}
	if module.service.GetHealth().Status != "stopped" {
		t.Fatalf("TFT service started despite exclusive ownership conflict: %q", module.service.GetHealth().Status)
	}

	if err := manager.Release(context.Background(), "hex"); err != nil {
		t.Fatal(err)
	}
	if lcuService.stops != 1 || ocrService.stops != 1 {
		t.Fatalf("Hex release did not stop shared services: LCU=%d OCR=%d", lcuService.stops, ocrService.stops)
	}
	if err := module.Start(context.Background()); err != nil {
		t.Fatalf("TFT should start after Hex releases shared services: %v", err)
	}
	if lcuService.starts != 2 || ocrService.starts != 2 {
		t.Fatalf("shared services were not restarted for TFT: LCU=%d OCR=%d", lcuService.starts, ocrService.starts)
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if lcuService.stops != 2 || ocrService.stops != 2 {
		t.Fatalf("TFT release did not stop shared services: LCU=%d OCR=%d", lcuService.stops, ocrService.stops)
	}
}

func TestTFTStartupFailureReleasesSharedServices(t *testing.T) {
	lcuService, ocrService := &sharedServiceCounter{}, &sharedServiceCounter{}
	manager, err := shared.NewManager(lcuService, ocrService)
	if err != nil { t.Fatal(err) }
	module := NewTFTModule(NewTFTService(config.DefaultTFTConfig(), ""), manager)
	if err := module.Start(context.Background()); err == nil { t.Fatal("expected TFT startup failure") }
	if lcuService.starts != 1 || ocrService.starts != 1 || lcuService.stops != 1 || ocrService.stops != 1 {
		t.Fatalf("shared services were not released after failed TFT startup: LCU=%+v OCR=%+v", lcuService, ocrService)
	}
	if manager.ConsumerCount() != 0 { t.Fatal("failed TFT startup retained a shared-service reference") }
}


func TestTFTUpdateSettingsAcceptsAllThreeModes(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig(), filepath.Join(t.TempDir(), "tft"))
	for _, mode := range []string{
		config.TFTRankedModeSolo,
		config.TFTModeNormal,
		config.TFTRankedModeDoubleUp,
	} {
		saved, err := service.UpdateSettings(mode, 5, 100000)
		if err != nil {
			t.Fatalf("UpdateSettings(%q) failed: %v", mode, err)
		}
		if saved.RankedMode != mode {
			t.Fatalf("UpdateSettings(%q) saved mode %q", mode, saved.RankedMode)
		}
		if got := service.Config().RankedMode; got != mode {
			t.Fatalf("service config mode = %q, want %q", got, mode)
		}
	}
}

func TestTFTModuleStartUsesCentralizedStoragePaths(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data", "tft")
	cacheDir := filepath.Join(root, "cache", "tft")
	logDir := filepath.Join(root, "logs", "tft")
	service := NewTFTServiceWithPaths(config.DefaultTFTConfig(), dataDir, cacheDir, logDir, nil, nil, nil)
	module := NewTFTModule(service)
	if err := module.Start(context.Background()); err != nil { t.Fatalf("start TFT with centralized paths: %v", err) }
	defer module.Stop(context.Background())

	for _, dir := range []string{dataDir, cacheDir, logDir, filepath.Join(dataDir, "history")} {
		info, err := os.Stat(dir)
		if err != nil { t.Fatalf("expected centralized TFT directory %q: %v", dir, err) }
		if !info.IsDir() { t.Fatalf("TFT storage path %q is not a directory", dir) }
	}
	if service.historyService == nil || service.historyService.dataRoot != filepath.Join(dataDir, "history") {
		t.Fatalf("TFT history is not stored under persistent data: %#v", service.historyService)
	}
	for _, legacy := range []string{filepath.Join(dataDir, "data"), filepath.Join(dataDir, "cache"), filepath.Join(dataDir, "logs")} {
		if _, err := os.Stat(legacy); !os.IsNotExist(err) { t.Fatalf("TFT created a nested legacy directory %q: %v", legacy, err) }
	}
}
