package lolhex

import (
	"context"
	"strings"
	"testing"
	"net/http"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/shared"
)

func TestLOLHexModuleReportsMissingBuiltInService(t *testing.T) {
	module := NewLOLHexModule(nil)
	if module.StartOnApplicationLaunch() {
		t.Fatal("LOL Hex must remain manually started")
	}
	err := module.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "内置服务不可用") {
		t.Fatalf("expected a clear unavailable-service error, got %v", err)
	}
	if err := module.Stop(context.Background()); err != nil {
		t.Fatalf("stopping an unavailable module should be safe: %v", err)
	}
}


type moduleTestSharedService struct {
	starts int
	stops  int
}

func (s *moduleTestSharedService) Start(context.Context) error {
	s.starts++
	return nil
}

func (s *moduleTestSharedService) Stop(context.Context) error {
	s.stops++
	return nil
}

func TestLOLHexModuleReleasesSharedServicesWhenGoRuntimeCannotStart(t *testing.T) {
	lcu := &moduleTestSharedService{}
	ocr := &moduleTestSharedService{}
	screenshot := &moduleTestSharedService{}
	manager, err := shared.NewManager(lcu, ocr, screenshot)
	if err != nil {
		t.Fatal(err)
	}
	service := &LOLHexService{
		host: "127.0.0.1",
		port: 1,
		client: &http.Client{Timeout: 50 * time.Millisecond},
	}
	module := NewLOLHexModule(service, manager)
	if err := module.Start(context.Background()); err == nil {
		t.Fatal("module startup should fail without shared service adapters")
	}
	if manager.ConsumerCount() != 0 {
		t.Fatalf("failed startup retained shared consumer lease: %d", manager.ConsumerCount())
	}
	for name, current := range map[string]*moduleTestSharedService{"LCU": lcu, "OCR": ocr, "screenshot": screenshot} {
		if current.starts != 1 || current.stops != 1 {
			t.Fatalf("%s lifecycle = starts:%d stops:%d, want 1/1", name, current.starts, current.stops)
		}
	}
}
