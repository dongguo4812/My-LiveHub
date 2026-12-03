package shared

import (
	"context"
	"sync"
	"testing"
	"time"
)

type parallelStartService struct {
	entered chan<- struct{}
	release <-chan struct{}
}
func (s parallelStartService) Start(context.Context) error {
	s.entered <- struct{}{}
	<-s.release
	return nil
}
func (s parallelStartService) Stop(context.Context) error { return nil }

func TestAcquireStartsServicesAfterLCUConcurrently(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	lcu := &fakeService{}
	manager, err := NewManager(lcu, parallelStartService{entered:entered, release:release}, parallelStartService{entered:entered, release:release})
	if err != nil { t.Fatal(err) }
	if err := manager.SetServiceNames("LCU", "OCR", "截图选择器"); err != nil { t.Fatal(err) }
	done := make(chan error, 1)
	go func() { done <- manager.Acquire(context.Background(), "hex") }()
	if lcu.starts != 1 { t.Fatalf("LCU must start first, got %d starts", lcu.starts) }
	for i:=0; i<2; i++ {
		select {
		case <-entered:
		case <-time.After(3*time.Second):
			close(release)
			t.Fatal("OCR and screenshot selector were not started concurrently")
		}
	}
	close(release)
	select {
	case err := <-done:
		if err != nil { t.Fatal(err) }
	case <-time.After(3*time.Second):
		t.Fatal("Acquire did not finish after both shared services became ready")
	}
	if manager.ConsumerCount()!=1 { t.Fatal("consumer lease was not registered after successful startup") }
	if err := manager.Release(context.Background(), "hex"); err != nil { t.Fatal(err) }
	_ = sync.Once{} // keep the test's lifecycle intentionally independent of scheduling order
}
