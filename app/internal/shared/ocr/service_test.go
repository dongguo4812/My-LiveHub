package ocr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkerCommandUsesBundledPythonScript(t *testing.T) {
	root := t.TempDir()
	workerRoot := filepath.Join(root, "ocr", "runtime")
	pythonRoot := filepath.Join(root, "python")
	if err := os.MkdirAll(workerRoot, 0o755); err != nil { t.Fatal(err) }
	if err := os.MkdirAll(pythonRoot, 0o755); err != nil { t.Fatal(err) }
	workerScript := filepath.Join(workerRoot, "worker.py")
	pythonExe := filepath.Join(pythonRoot, "python.exe")
	if err := os.WriteFile(workerScript, []byte(""), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(pythonExe, []byte(""), 0o600); err != nil { t.Fatal(err) }
	service, err := NewService(workerRoot, pythonRoot)
	if err != nil { t.Fatal(err) }
	command, err := service.workerCommand()
	if err != nil { t.Fatal(err) }
	if command.Path != pythonExe { t.Fatalf("interpreter = %q, want %q", command.Path, pythonExe) }
	if len(command.Args) != 2 || command.Args[1] != workerScript {
		t.Fatalf("worker command args = %#v", command.Args)
	}
}

func TestReapExitedWorkerClearsStaleProcessState(t *testing.T) {
	processErr := errors.New("worker crashed")
	done := make(chan error, 1)
	done <- processErr
	service := &Service{
		command: &exec.Cmd{},
		done:    done,
		baseURL: "http://127.0.0.1:12345",
		token:   "token",
	}
	service.mu.Lock()
	exited, err := service.reapExitedLocked()
	service.mu.Unlock()
	if !exited || !errors.Is(err, processErr) {
		t.Fatalf("reap result = exited:%v err:%v", exited, err)
	}
	if service.command != nil || service.done != nil || service.baseURL != "" || service.token != "" {
		t.Fatalf("stale worker state was retained: %+v", service)
	}
}

func TestReapExitedWorkerKeepsLiveProcessState(t *testing.T) {
	done := make(chan error, 1)
	command := &exec.Cmd{}
	service := &Service{command: command, done: done, baseURL: "http://127.0.0.1:12345", token: "token"}
	service.mu.Lock()
	exited, err := service.reapExitedLocked()
	service.mu.Unlock()
	if exited || err != nil {
		t.Fatalf("live worker reported exited: exited:%v err:%v", exited, err)
	}
	if service.command != command || service.done != done {
		t.Fatal("live worker state was cleared")
	}
}


func TestBridgeConfigDoesNotConsumeWorkerExitSignal(t *testing.T) {
	processErr := errors.New("worker crashed")
	done := make(chan error, 1)
	done <- processErr
	service := &Service{
		command: &exec.Cmd{},
		done:    done,
		baseURL: "http://127.0.0.1:12345",
		token:   "token",
	}
	if _, _, err := service.BridgeConfig(); !errors.Is(err, processErr) {
		t.Fatalf("BridgeConfig error = %v, want worker exit", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, processErr) {
			t.Fatalf("preserved worker exit = %v, want %v", err, processErr)
		}
	default:
		t.Fatal("BridgeConfig consumed the worker exit signal")
	}
}
