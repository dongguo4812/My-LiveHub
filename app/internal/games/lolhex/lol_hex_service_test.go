package lolhex

import (
	"os"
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

func TestHexRuntimeCloseUnstartedReleasesLogFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "hex-runtime-*.log")
	if err != nil {
		t.Fatal(err)
	}
	runtime := &HexRuntime{logFile: file}
	if err := runtime.CloseUnstarted(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("after close")); err == nil {
		t.Fatal("unstarted runtime log file remained open")
	}
	if runtime.logFile != nil {
		t.Fatal("unstarted runtime retained a closed log file")
	}
}
