package lolhex

import (
	"context"
	"errors"
	"testing"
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
