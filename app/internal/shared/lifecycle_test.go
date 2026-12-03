package shared

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"testing"
)

type fakeService struct { starts, stops int; startErr, stopErr error }
func (s *fakeService) Start(context.Context) error { s.starts++; return s.startErr }
func (s *fakeService) Stop(context.Context) error { s.stops++; return s.stopErr }

func TestSharedServicesAreExclusiveAndStopOnRelease(t *testing.T) {
	lcu, ocr := &fakeService{}, &fakeService{}
	manager, err := NewManager(lcu, ocr); if err != nil { t.Fatal(err) }
	if err := manager.SetServiceNames("LCU", "OCR"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if err := manager.Acquire(context.Background(), "tft"); err == nil || !strings.Contains(err.Error(), "hex") { t.Fatalf("expected TFT to be rejected while Hex owns services, got %v", err) }
	if lcu.starts != 1 || ocr.starts != 1 { t.Fatalf("unexpected starts: LCU=%d OCR=%d", lcu.starts, ocr.starts) }
	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	if lcu.stops != 1 || ocr.stops != 1 { t.Fatalf("services must stop when active module releases: LCU=%d OCR=%d", lcu.stops, ocr.stops) }
	if err := manager.Acquire(context.Background(), "tft"); err != nil { t.Fatalf("TFT should start after Hex stops: %v", err) }
	if lcu.starts != 2 || ocr.starts != 2 { t.Fatalf("services should restart for TFT: LCU=%d OCR=%d", lcu.starts, ocr.starts) }
	if err := manager.Release(context.Background(), "tft"); err != nil { t.Fatal(err) }
}

func TestSharedAcquireIsIdempotentPerConsumer(t *testing.T) {
	service := &fakeService{}; manager, _ := NewManager(service)
	for i:=0;i<2;i++ { if err:=manager.Acquire(context.Background(),"hex");err!=nil{t.Fatal(err)} }
	if service.starts!=1||manager.ConsumerCount()!=1{t.Fatalf("unexpected acquire state: starts=%d consumers=%d",service.starts,manager.ConsumerCount())}
	if err:=manager.Release(context.Background(),"hex");err!=nil{t.Fatal(err)}
	if service.stops!=1{t.Fatalf("stop count = %d, want 1",service.stops)}
}
func TestSharedAcquireRollsBackOnStartupFailure(t *testing.T) {
	first:=&fakeService{};second:=&fakeService{startErr:errors.New("failed")};manager,_:=NewManager(first,second)
	if err:=manager.Acquire(context.Background(),"hex");err==nil{t.Fatal("expected startup failure")}
	if first.starts!=1||first.stops!=1{t.Fatalf("first service was not rolled back: %+v",first)}
	if manager.ConsumerCount()!=0{t.Fatal("failed acquire must not register consumer")}
}
func TestSharedReleaseRetriesFailedShutdown(t *testing.T) {
	service:=&fakeService{stopErr:errors.New("busy")};manager,_:=NewManager(service)
	if err:=manager.Acquire(context.Background(),"hex");err!=nil{t.Fatal(err)}
	if err:=manager.Release(context.Background(),"hex");err==nil{t.Fatal("expected shutdown error")}
	service.stopErr=nil
	if err:=manager.Release(context.Background(),"hex");err!=nil{t.Fatal(err)}
	if service.starts!=1||service.stops!=2{t.Fatalf("unexpected retry state: %+v",service)}
}
func TestNextConsumerRetriesIncompletePreviousShutdown(t *testing.T) {
	service:=&fakeService{stopErr:errors.New("worker still stopping")}
	manager,_:=NewManager(service)
	if err:=manager.Acquire(context.Background(),"hex");err!=nil{t.Fatal(err)}
	if err:=manager.Release(context.Background(),"hex");err==nil{t.Fatal("expected first shutdown to fail")}
	if err:=manager.Acquire(context.Background(),"tft");err==nil{t.Fatal("new module must not acquire a service that failed to stop")}
	service.stopErr=nil
	if err:=manager.Acquire(context.Background(),"tft");err!=nil{t.Fatalf("new module should acquire after stale service is stopped: %v",err)}
	if service.starts!=2||service.stops!=3{t.Fatalf("unexpected recovery lifecycle: %+v",service)}
	if err:=manager.Release(context.Background(),"tft");err!=nil{t.Fatal(err)}
}

func TestSharedManagerCloseStopsActiveServices(t *testing.T) {
	service:=&fakeService{};manager,_:=NewManager(service)
	if err:=manager.Acquire(context.Background(),"tft");err!=nil{t.Fatal(err)}
	if err:=manager.Close(context.Background());err!=nil{t.Fatal(err)}
	if service.stops!=1{t.Fatalf("stop count = %d, want 1",service.stops)}
	if err:=manager.Acquire(context.Background(),"hex");err==nil{t.Fatal("closed manager accepted a consumer")}
}
func TestSharedServiceSnapshotReportsExclusiveOwner(t *testing.T) {
	service:=&fakeService{};manager,_:=NewManager(service);if err:=manager.SetServiceNames("OCR");err!=nil{t.Fatal(err)}
	if err:=manager.Acquire(context.Background(),"hex");err!=nil{t.Fatal(err)}
	snapshot:=manager.Snapshot();if len(snapshot)!=1||!snapshot[0].Running||snapshot[0].ConsumerCount!=1||snapshot[0].Consumers[0]!="hex"{t.Fatalf("unexpected snapshot: %+v",snapshot)}
	if err:=manager.Release(context.Background(),"hex");err!=nil{t.Fatal(err)}
}


func TestSharedAcquireRetainsPartiallyStartedServiceWhenRollbackFails(t *testing.T) {
	first := &fakeService{}
	second := &fakeService{startErr: errors.New("startup failed"), stopErr: errors.New("partial worker still running")}
	manager, _ := NewManager(first, second)
	if err := manager.Acquire(context.Background(), "hex"); err == nil {
		t.Fatal("expected startup failure")
	}
	if manager.IsRunning() {
		t.Fatal("manager must not report all services running after failed acquire")
	}
	second.startErr = nil
	second.stopErr = nil
	if err := manager.Acquire(context.Background(), "tft"); err != nil {
		t.Fatalf("next acquire should retry partial cleanup before starting: %v", err)
	}
	if second.starts != 2 || second.stops != 2 {
		t.Fatalf("partial service ownership was not retained: %+v", second)
	}
	if err := manager.Release(context.Background(), "tft"); err != nil {
		t.Fatal(err)
	}
}

type concurrentFakeService struct {
	started chan struct{}
	release chan struct{}
	startErr error
	mu sync.Mutex
	stops int
}

func (s *concurrentFakeService) Start(context.Context) error {
	s.started <- struct{}{}
	<-s.release
	return s.startErr
}
func (s *concurrentFakeService) Stop(context.Context) error {
	s.mu.Lock()
	s.stops++
	s.mu.Unlock()
	return nil
}

func TestSharedWorkersStartConcurrentlyAfterLCU(t *testing.T) {
	lcu := &fakeService{}
	ocr := &concurrentFakeService{started: make(chan struct{}, 1), release: make(chan struct{})}
	selector := &concurrentFakeService{started: make(chan struct{}, 1), release: make(chan struct{})}
	manager, _ := NewManager(lcu, ocr, selector)
	done := make(chan error, 1)
	go func() { done <- manager.Acquire(context.Background(), "hex") }()

	select {
	case <-ocr.started:
	case <-time.After(time.Second):
		t.Fatal("OCR did not start")
	}
	select {
	case <-selector.started:
	case <-time.After(time.Second):
		t.Fatal("screenshot selector did not start concurrently with OCR")
	}
	if lcu.starts != 1 {
		t.Fatalf("LCU must start before workers; starts=%d", lcu.starts)
	}
	close(ocr.release)
	close(selector.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := manager.Release(context.Background(), "hex"); err != nil {
		t.Fatal(err)
	}
}

func TestSharedWorkerRollbackRetainsRunningStateWhenStopFails(t *testing.T) {
	first := &fakeService{}
	second := &fakeService{startErr: errors.New("worker startup failed")}
	manager, _ := NewManager(first, second)
	if err := manager.Acquire(context.Background(), "hex"); err == nil {
		t.Fatal("expected startup failure")
	}
	if manager.services[0].running {
		t.Fatal("successfully rolled-back LCU must not remain running")
	}
}
