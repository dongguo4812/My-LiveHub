package shared

import (
	"context"
	"errors"
	"testing"
)

type fakeService struct {
	starts int
	stops  int
	startErr error
	stopErr error
}

func (s *fakeService) Start(context.Context) error {
	s.starts++
	return s.startErr
}
func (s *fakeService) Stop(context.Context) error {
	s.stops++
	return s.stopErr
}

func TestSharedServicesStartOnceAndStopAfterLastConsumer(t *testing.T) {
	lcu, ocr := &fakeService{}, &fakeService{}
	manager, err := NewManager(lcu, ocr)
	if err != nil { t.Fatal(err) }
	if err := manager.SetServiceNames("LCU", "OCR"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "tft"); err != nil { t.Fatal(err) }
	if lcu.starts != 1 || ocr.starts != 1 { t.Fatalf("shared services started more than once: LCU=%d OCR=%d", lcu.starts, ocr.starts) }
	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if lcu.stops != 0 || ocr.stops != 0 { t.Fatal("shared services stopped while TFT still holds a reference") }
	if err := manager.Release(context.Background(), "tft"); err != nil { t.Fatal(err) }
	if lcu.stops != 1 || ocr.stops != 1 { t.Fatalf("last release must stop services once: LCU=%d OCR=%d", lcu.stops, ocr.stops) }
}

func TestSharedAcquireIsIdempotentPerConsumer(t *testing.T) {
	service := &fakeService{}
	manager, _ := NewManager(service)
	for i := 0; i < 2; i++ {
		if err := manager.Acquire(context.Background(), "hex"); err != nil { t.Fatal(err) }
	}
	if service.starts != 1 || manager.ConsumerCount() != 1 { t.Fatalf("unexpected acquire state: starts=%d consumers=%d", service.starts, manager.ConsumerCount()) }
	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if service.stops != 1 { t.Fatalf("stop count = %d, want 1", service.stops) }
}

func TestSharedAcquireRollsBackOnStartupFailure(t *testing.T) {
	first := &fakeService{}
	second := &fakeService{startErr: errors.New("failed")}
	manager, _ := NewManager(first, second)
	if err := manager.Acquire(context.Background(), "hex"); err == nil { t.Fatal("expected startup failure") }
	if first.starts != 1 || first.stops != 1 { t.Fatalf("first service was not rolled back: %+v", first) }
	if manager.ConsumerCount() != 0 { t.Fatal("failed acquire must not register consumer") }
}

func TestSharedReleaseRetriesFailedShutdownWithoutReacquiring(t *testing.T) {
	service := &fakeService{stopErr: errors.New("busy")}
	manager, _ := NewManager(service)
	if err := manager.Acquire(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "tft"); err != nil { t.Fatal(err) }
	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if err := manager.Release(context.Background(), "tft"); err == nil { t.Fatal("expected shutdown error") }
	if manager.ConsumerCount() != 0 { t.Fatal("failed final release must clear the stopped module reference") }
	if service.starts != 1 { t.Fatal("failed stop must not cause duplicate service start") }
	service.stopErr = nil
	if err := manager.Release(context.Background(), "tft"); err != nil { t.Fatal(err) }
	if manager.ConsumerCount() != 0 { t.Fatal("reference not released after successful retry") }
}

func TestSharedManagerCloseStopsActiveServices(t *testing.T) {
	service := &fakeService{}
	manager, _ := NewManager(service)
	if err := manager.Acquire(context.Background(), "tft"); err != nil { t.Fatal(err) }
	if err := manager.Close(context.Background()); err != nil { t.Fatal(err) }
	if service.stops != 1 { t.Fatalf("stop count = %d, want 1", service.stops) }
	if err := manager.Acquire(context.Background(), "hex"); err == nil { t.Fatal("closed manager accepted a consumer") }
}


func TestSharedServiceSnapshotReportsLifecycleAndConsumers(t *testing.T) {
	service := &fakeService{}
	manager, err := NewManager(service)
	if err != nil { t.Fatal(err) }
	if err := manager.SetServiceNames("OCR"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "tft"); err != nil { t.Fatal(err) }

	snapshot := manager.Snapshot()
	if len(snapshot) != 1 { t.Fatalf("snapshot entries = %d, want 1", len(snapshot)) }
	item := snapshot[0]
	if !item.Running || item.StartCount != 1 || item.StopCount != 0 || item.ConsumerCount != 2 {
		t.Fatalf("unexpected running snapshot: %+v", item)
	}
	if len(item.Consumers) != 2 || item.Consumers[0] != "hex" || item.Consumers[1] != "tft" {
		t.Fatalf("unexpected consumers: %#v", item.Consumers)
	}

	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	snapshot = manager.Snapshot()
	if !snapshot[0].Running || snapshot[0].ConsumerCount != 1 || snapshot[0].Consumers[0] != "tft" {
		t.Fatalf("unexpected snapshot after releasing Hex: %+v", snapshot[0])
	}
	if err := manager.Release(context.Background(), "tft"); err != nil { t.Fatal(err) }
	snapshot = manager.Snapshot()
	if snapshot[0].Running || snapshot[0].StartCount != 1 || snapshot[0].StopCount != 1 || snapshot[0].ConsumerCount != 0 {
		t.Fatalf("unexpected stopped snapshot: %+v", snapshot[0])
	}
}
