package desktop

import (
	"context"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func TestTFTModuleIsManuallyStarted(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig())
	module := NewTFTModule(service)
	if module.StartOnApplicationLaunch() {
		t.Fatal("TFT must not start background work automatically")
	}
	if service.IsRunning() {
		t.Fatal("new TFT service must be stopped")
	}
}

func TestTFTModuleStartAndStopAreIdempotent(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig())
	module := NewTFTModule(service)
	ctx := context.Background()

	if err := module.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !service.IsRunning() {
		t.Fatal("TFT service should be running after Start")
	}
	if err := module.Start(ctx); err != nil {
		t.Fatalf("repeated Start should be safe: %v", err)
	}
	if err := module.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if service.IsRunning() {
		t.Fatal("TFT service should be stopped after Stop")
	}
	if err := module.Stop(ctx); err != nil {
		t.Fatalf("repeated Stop should be safe: %v", err)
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
