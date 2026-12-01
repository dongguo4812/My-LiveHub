package lolhex

import (
	"net"
	"net/http"
	"net/http/httptest"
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
	service:=&LOLHexService{host:"127.0.0.1",port:1,client:&http.Client{Timeout:100*time.Millisecond}}
	status:=service.GetStatus()
	if status.State!="stopped"||status.Running||status.Owned||status.External {
		t.Fatalf("unexpected stopped service status: %+v",status)
	}
}

func TestLOLHexServiceRefusesToStopExternalRuntime(t *testing.T) {
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
		if r.URL.Path!="/api/health" { http.NotFound(w,r);return }
		w.Header().Set("Content-Type","application/json")
		_,_=w.Write([]byte(`{"ready":true}`))
	}))
	defer server.Close()
	service:=&LOLHexService{
		host:"127.0.0.1",
		port:server.Listener.Addr().(*net.TCPAddr).Port,
		client:server.Client(),
	}
	status:=service.GetStatus()
	if !status.External||status.Owned||!status.Running {
		t.Fatalf("external runtime was not identified: %+v",status)
	}
	if _, err := service.Stop(); err == nil {
		t.Fatal("Stop must not terminate a runtime not owned by this Go service")
	}
	if !service.health() {
		t.Fatal("external runtime was terminated by Stop")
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
