package lolhex

import (
	"bytes"
	"log"
	"testing"
	"time"
)

func TestLOLHexStopCleanupTimeoutIsBounded(t *testing.T) {
	if lolHexStopCleanupTimeout < 8*time.Second || lolHexStopCleanupTimeout > time.Minute {
		t.Fatalf("unexpected Go runtime shutdown timeout: %s", lolHexStopCleanupTimeout)
	}
}

func TestLOLHexServiceReportsStoppedWithoutOwnedRuntime(t *testing.T) {
	service:=&LOLHexService{host:"127.0.0.1",port:1}
	status:=service.GetStatus()
	if status.State!="stopped"||status.Running||status.Owned {
		t.Fatalf("unexpected stopped service status: %+v",status)
	}
}

func TestHexRuntimeCloseUnstartedKeepsSharedLoggerUsable(t *testing.T) {
	var output bytes.Buffer
	logger := log.New(&output, "[LOL Hex] ", 0)
	runtime := &HexRuntime{logger: logger}
	if err := runtime.CloseUnstarted(); err != nil {
		t.Fatal(err)
	}
	runtime.logger.Printf("shared logger remains available")
	if got := output.String(); got != "[LOL Hex] shared logger remains available\n" {
		t.Fatalf("shared logger output = %q", got)
	}
}
