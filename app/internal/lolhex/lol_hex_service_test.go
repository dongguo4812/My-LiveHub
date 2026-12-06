package lolhex

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"strings"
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
	logger := logging.NewModuleLogger(slog.NewTextHandler(&output, nil), "lolhex")
	runtime := &HexRuntime{logger: logger}
	if err := runtime.CloseUnstarted(); err != nil {
		t.Fatal(err)
	}
	runtime.logger.Printf("shared logger remains available")
	if got := output.String(); !strings.Contains(got, "shared logger remains available") {
		t.Fatalf("shared logger output = %q", got)
	}
}
