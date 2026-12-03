package shared

import (
	"context"
	"testing"
	"time"
)

type firstServiceSignal struct { ready chan<- struct{} }
func (s firstServiceSignal) Start(context.Context) error { s.ready <- struct{}{}; return nil }
func (s firstServiceSignal) Stop(context.Context) error { return nil }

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
	lcuReady := make(chan struct{}, 1)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	manager, err := NewManager(firstServiceSignal{ready:lcuReady}, parallelStartService{entered:entered, release:release}, parallelStartService{entered:entered, release:release})
	if err != nil { t.Fatal(err) }
	if err := manager.SetServiceNames("LCU", "OCR", "截图选择器"); err != nil { t.Fatal(err) }
	done := make(chan error, 1)
	go func() { done <- manager.Acquire(context.Background(), "hex") }()
	select {
	case <-lcuReady:
	case <-time.After(3*time.Second):
		t.Fatal("LCU was not started first")
	}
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
}
