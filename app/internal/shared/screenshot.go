package shared

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type ScreenshotSelectorService struct {
	runtimeDir    string
	hexRuntimeDir string
	configPath    string
	mu sync.Mutex
	consumer string
	cmd *exec.Cmd
	processDone <-chan error
	workerPID int
	launcherPID int
	workDir string
	outputDir string
	hexScreenshotDir string
	tempRoot string
	statusFile string
	stopFile string
	triggerFile string
	eventDir string
	events chan string
	logger *log.Logger
	watchCancel context.CancelFunc
	watchDone chan struct{}
}

func NewScreenshotSelectorService(runtimeDir, hexRuntimeDir, configPath string, storageRoots ...string) (*ScreenshotSelectorService, error) {
	if strings.TrimSpace(runtimeDir) == "" {
		return nil, errors.New("shared screenshot runtime directory is empty")
	}
	if strings.TrimSpace(hexRuntimeDir) == "" {
		return nil, errors.New("LOL Hex runtime directory is empty")
	}
	return &ScreenshotSelectorService{
		runtimeDir: runtimeDir, hexRuntimeDir: hexRuntimeDir,
		configPath: strings.TrimSpace(configPath),
		hexScreenshotDir: func() string { if len(storageRoots)>0 { return strings.TrimSpace(storageRoots[0]) }; return "" }(),
		tempRoot: func() string { if len(storageRoots)>1 { return strings.TrimSpace(storageRoots[1]) }; return "" }(),
		events: make(chan string, 16), logger: log.Default(),
	}, nil
}

// SetConsumer selects the output contract before the shared manager starts the worker.
func (s *ScreenshotSelectorService) SetConsumer(consumer string) {
	if s==nil { return }
	s.mu.Lock(); defer s.mu.Unlock()
	s.consumer=consumer
}

func (s *ScreenshotSelectorService) IsRunning() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	statusFile := s.statusFile
	s.mu.Unlock()
	return selectorWorkerState(statusFile) == "ready"
}

func selectorWorkerState(statusFile string) string {
	if statusFile == "" {
		return ""
	}
	data, err := os.ReadFile(statusFile)
	if err != nil {
		return ""
	}
	var status struct {
		State string `json:"state"`
	}
	if json.Unmarshal(data, &status) != nil {
		return ""
	}
	return status.State
}

func (s *ScreenshotSelectorService) Events() <-chan string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

func (s *ScreenshotSelectorService) Trigger() error {
	if s==nil { return errors.New("shared screenshot selector unavailable") }
	s.mu.Lock(); path, statusFile := s.triggerFile, s.statusFile; s.mu.Unlock()
	if path == "" || selectorWorkerState(statusFile) != "ready" { return errors.New("shared screenshot selector is not running") }
	return os.WriteFile(path,[]byte("capture"),0600)
}

func (s *ScreenshotSelectorService) Start(ctx context.Context) error {
	if s==nil { return errors.New("shared screenshot selector unavailable") }
	if runtime.GOOS != "windows" { return errors.New("shared screenshot selector currently supports Windows only") }
	if ctx==nil { return errors.New("shared screenshot selector requires context") }
	s.mu.Lock()
	if s.workDir != "" {
		s.mu.Unlock()
		if stopErr := s.Stop(context.Background()); stopErr != nil {
			return fmt.Errorf("previous shared screenshot selector is still active: %w", stopErr)
		}
		return s.Start(ctx)
	}
	if s.watchDone != nil {
		s.mu.Unlock()
		s.cleanupWorkDir()
		return s.Start(ctx)
	}
	// Each module lease gets a fresh event queue so captures from a previous
	// Hex/TFT session cannot leak into the next consumer.
	s.events = make(chan string, 16)
	consumer:=s.consumer
	if consumer=="" { consumer="tft" }
	if s.tempRoot != "" {
		if err := os.MkdirAll(s.tempRoot, 0o700); err != nil { s.mu.Unlock(); return fmt.Errorf("create shared screenshot selector temp root: %w", err) }
	}
	workDir,err:=os.MkdirTemp(s.tempRoot,"my-livehub-shared-selector-")
	if err!=nil { s.mu.Unlock(); return err }
	s.workDir=workDir
	s.workerPID, s.launcherPID = 0, 0
	s.statusFile=filepath.Join(workDir,"status.json")
	s.stopFile=filepath.Join(workDir,"stop")
	s.triggerFile=filepath.Join(workDir,"trigger")
	s.eventDir=filepath.Join(workDir,"events")
	if err=os.MkdirAll(s.eventDir,0700);err!=nil { s.mu.Unlock(); _=os.RemoveAll(workDir); return err }
	if consumer=="hex" && s.hexScreenshotDir != "" {
		s.outputDir = s.hexScreenshotDir
	} else if consumer=="hex" {
		rawDir:="screenshots/inbox"
		if s.configPath!="" {
			if data,readErr:=os.ReadFile(s.configPath);readErr==nil {
				var cfg struct{ ScreenshotDir string `json:"screenshot_dir"` }
				if json.Unmarshal(data,&cfg)==nil && strings.TrimSpace(cfg.ScreenshotDir)!="" { rawDir=strings.TrimSpace(cfg.ScreenshotDir) }
			}
		}
		rawDir=os.ExpandEnv(rawDir)
		if strings.HasPrefix(rawDir,"~/") || strings.HasPrefix(rawDir,"~\\") { if home,homeErr:=os.UserHomeDir();homeErr==nil { rawDir=filepath.Join(home,rawDir[2:]) } }
		if !filepath.IsAbs(rawDir) { rawDir=filepath.Join(s.hexRuntimeDir,rawDir) }
		s.outputDir=filepath.Clean(rawDir)
	} else { s.outputDir=filepath.Join(workDir,"captures") }
	if err=os.MkdirAll(s.outputDir,0700);err!=nil { s.mu.Unlock(); _=os.RemoveAll(workDir); return err }
	statusFile,stopFile,triggerFile,eventDir,outputDir:=s.statusFile,s.stopFile,s.triggerFile,s.eventDir,s.outputDir
	s.mu.Unlock()

	exe := filepath.Join(s.runtimeDir, "dist", "screenshot_selector", "screenshot_selector.exe")
	if _, err = os.Stat(exe); err != nil {
		exe = filepath.Join(s.runtimeDir, "dist", "screenshot_selector.exe")
	}
	if _, err = os.Stat(exe); err != nil {
		exe = filepath.Join(s.runtimeDir, "screenshot_selector.exe")
	}
	var cmd *exec.Cmd
	if _,err=os.Stat(exe);err==nil {
		cmd=exec.Command(exe,"--shared-selector-worker","--output-dir",outputDir,"--event-dir",eventDir,"--status-file",statusFile,"--stop-file",stopFile,"--trigger-file",triggerFile,"--parent-pid",fmt.Sprintf("%d",os.Getpid()))
	} else {
		python:=strings.TrimSpace(os.Getenv("MY_LIVEHUB_PYTHON"))
		candidates:=[]string{filepath.Join(s.runtimeDir,".venv","Scripts","pythonw.exe"),filepath.Join(s.runtimeDir,".venv","Scripts","python.exe")}
		if python!="" { candidates=append([]string{python},candidates...) }
		for _,candidate:=range candidates { if _,statErr:=os.Stat(candidate);statErr==nil { python=candidate; break } }
		if python=="" { if _,lookErr:=exec.LookPath("pythonw");lookErr==nil { python="pythonw" } else { python="python" } }
		if _,lookErr:=exec.LookPath(python);lookErr!=nil { s.cleanupWorkDir(); return fmt.Errorf("shared screenshot selector Python runtime not found: %w",lookErr) }
		cmd=exec.Command(python, filepath.Join(s.runtimeDir, "shared_selector_launcher.py"), "--shared-selector-worker", "--output-dir", outputDir, "--event-dir", eventDir, "--status-file", statusFile, "--stop-file", stopFile, "--trigger-file", triggerFile, "--parent-pid", fmt.Sprintf("%d", os.Getpid()))
		cmd.Dir=s.runtimeDir
	}
	cmd.Stdout=log.Writer(); cmd.Stderr=log.Writer()
	configureBackgroundProcess(cmd)
	if err=cmd.Start();err!=nil { s.cleanupWorkDir(); return fmt.Errorf("start shared screenshot selector: %w",err) }
	done:=make(chan error,1)
	s.mu.Lock(); s.cmd=cmd; s.processDone=done; s.mu.Unlock()
	go func(){
		processErr:=cmd.Wait()
		done<-processErr
		close(done)
		s.mu.Lock()
		if s.cmd==cmd { s.cmd=nil; s.processDone=nil }
		s.mu.Unlock()
	}()

	deadline:=time.Now().Add(25*time.Second)
	doneChannel:=(<-chan error)(done)
	for time.Now().Before(deadline) {
		if err:=ctx.Err();err!=nil { _=s.Stop(context.Background()); return err }
		select {
		case processErr:=<-doneChannel:
			doneChannel=nil
			if processErr!=nil {
				message := ""
				if statusBytes, readErr := os.ReadFile(statusFile); readErr == nil {
					var status struct { State string `json:"state"`; Message string `json:"message"` }
					if json.Unmarshal(statusBytes, &status) == nil && status.State == "failed" { message = strings.TrimSpace(status.Message) }
				}
				s.mu.Lock(); s.cmd=nil; s.processDone=nil; s.mu.Unlock()
				s.cleanupWorkDir()
				if message != "" { return fmt.Errorf("shared screenshot selector startup failed: %s", message) }
				return fmt.Errorf("shared screenshot selector launcher exited before startup: %w",processErr)
			}
		default:
		}
		data,readErr:=os.ReadFile(statusFile)
		if readErr==nil {
			var status struct{ State string `json:"state"`; Message string `json:"message"`; PID int `json:"pid"`; LauncherPID int `json:"launcher_pid"` }
			if json.Unmarshal(data,&status)==nil {
				if status.State == "ready" {
					elevated, elevationErr := processIsElevated(status.PID)
					if elevationErr != nil || !elevated {
						_ = s.Stop(context.Background())
						if elevationErr != nil { return fmt.Errorf("verify screenshot selector administrator token: %w", elevationErr) }
						return errors.New("shared screenshot selector started without administrator privileges")
					}
					s.mu.Lock()
					s.workerPID, s.launcherPID = status.PID, status.LauncherPID
					s.mu.Unlock()
					watchCtx, cancel := context.WithCancel(context.Background())
					watchDone := make(chan struct{})
					s.mu.Lock()
					s.watchCancel, s.watchDone = cancel, watchDone
					s.mu.Unlock()
					go func() {
						defer close(watchDone)
						s.watchEvents(watchCtx)
					}()
					return nil
				}
				if status.State=="failed" { _=s.Stop(context.Background()); return fmt.Errorf("shared screenshot selector startup failed: %s",status.Message) }
			}
		}
		time.Sleep(100*time.Millisecond)
	}
	_ = s.Stop(context.Background())
	return errors.New("timed out waiting for shared screenshot selector to register F1")
}

func (s *ScreenshotSelectorService) watchEvents(ctx context.Context) {
	ticker:=time.NewTicker(80*time.Millisecond)
	defer ticker.Stop()
	for {
		select { case <-ctx.Done(): return; case <-ticker.C: }
		s.mu.Lock()
		dir, statusFile := s.eventDir, s.statusFile
		consumer:=s.consumer
		s.mu.Unlock()
		if dir == "" || selectorWorkerState(statusFile) != "ready" { return }
		entries,err:=os.ReadDir(dir)
		if err!=nil { continue }
		for _,entry:=range entries {
			if entry.IsDir()||!strings.HasSuffix(strings.ToLower(entry.Name()),".json") { continue }
			path:=filepath.Join(dir,entry.Name())
			data,readErr:=os.ReadFile(path)
			if readErr!=nil { continue }
			capturePath:=""
			if consumer=="tft"||consumer=="hex" {
				var event struct { Path string `json:"path"` }
				if json.Unmarshal(data,&event)==nil { capturePath=event.Path }
			}
			if capturePath == "" {
				// Malformed or irrelevant events cannot be delivered; remove them so
				// they do not permanently block the selector's event directory.
				_ = os.Remove(path)
				continue
			}
			select {
			case s.events <- capturePath:
				if s.logger != nil {
					s.logger.Printf("[shared screenshot] delivered %s capture event: %s", consumer, capturePath)
				}
				// Acknowledge the disk event only after it is durably handed to the
				// in-process consumer. If removal fails, duplicate delivery is safe:
				// the recognition pipeline deduplicates screenshots by filename.
				if err := os.Remove(path); err != nil && s.logger != nil {
					s.logger.Printf("[shared screenshot] remove delivered event %s: %v", path, err)
				}
			default:
				// Keep the event file for the next poll. Deleting it here loses a
				// capture whenever the bounded channel is temporarily full.
				if s.logger != nil {
					s.logger.Printf("[shared screenshot] event queue full; retaining %s", capturePath)
				}
			}
		}
	}
}

func (s *ScreenshotSelectorService) Stop(ctx context.Context) error {
	if s == nil { return nil }
	if ctx == nil { ctx = context.Background() }
	s.mu.Lock()
	cmd, stopFile, workDir, processDone := s.cmd, s.stopFile, s.workDir, s.processDone
	workerPID, launcherPID := s.workerPID, s.launcherPID
	s.mu.Unlock()
	if workDir == "" {
		s.cleanupWorkDir()
		return nil
	}
	if stopFile == "" {
		return errors.New("shared screenshot selector stop signal is unavailable")
	}
	if err := os.WriteFile(stopFile, []byte("stop"), 0600); err != nil && !errors.Is(err, os.ErrNotExist) { return err }
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	stopped := false
	workerFailure := ""
	var processExitErr error
	for !stopped {
		data, err := os.ReadFile(filepath.Join(workDir, "status.json"))
		if err == nil {
			var status struct { State string `json:"state"`; Message string `json:"message"`; PID int `json:"pid"`; LauncherPID int `json:"launcher_pid"` }
			if json.Unmarshal(data, &status) == nil && (status.State == "stopped" || status.State == "failed") {
				if status.State == "failed" { workerFailure = strings.TrimSpace(status.Message); if workerFailure == "" { workerFailure = "worker reported an unspecified shutdown failure" } }
				if status.PID > 0 { workerPID = status.PID }
				if status.LauncherPID > 0 { launcherPID = status.LauncherPID }
				s.mu.Lock(); s.workerPID, s.launcherPID = workerPID, launcherPID; s.mu.Unlock()
				stopped = true
				break
			}
		}
		if workerPID > 0 && !processIsRunning(workerPID) {
			if workerFailure == "" { workerFailure = "screenshot selector worker exited without a final shutdown status" }
			stopped = true
			break
		}
		select {
		case <-ctx.Done(): return ctx.Err()
		case <-deadline.C: return errors.New("shared screenshot selector did not stop cleanly; ownership retained")
		case <-ticker.C:
		}
	}
	if processDone != nil {
		select {
		case processErr, open := <-processDone:
			if open && processErr != nil { processExitErr = fmt.Errorf("shared screenshot selector exited with error: %w", processErr) }
		case <-ctx.Done(): return ctx.Err()
		case <-deadline.C: return errors.New("shared screenshot selector process did not exit; ownership retained")
		}
	}
	if err := waitForSelectorProcesses(ctx, deadline.C, workerPID, launcherPID); err != nil { return err }
	s.mu.Lock()
	watchCancel, watchDone := s.watchCancel, s.watchDone
	s.mu.Unlock()
	if watchCancel != nil {
		watchCancel()
	}
	if watchDone != nil {
		select {
		case <-watchDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	if s.cmd == cmd {
		s.cmd = nil
		s.processDone = nil
	}
	s.watchCancel, s.watchDone = nil, nil
	s.workerPID, s.launcherPID = 0, 0
	s.workDir = ""
	s.eventDir = ""
	s.outputDir = ""
	s.statusFile = ""
	s.stopFile = ""
	s.triggerFile = ""
	for {
		select {
		case <-s.events:
		default:
			s.mu.Unlock()
			if cleanupErr := os.RemoveAll(workDir); cleanupErr != nil { return cleanupErr }
			if processExitErr != nil { return processExitErr }
			if workerFailure != "" { return fmt.Errorf("shared screenshot selector worker shutdown failed: %s", workerFailure) }
			return nil
		}
	}
}

func (s *ScreenshotSelectorService) cleanupWorkDir() {
	s.mu.Lock()
	dir := s.workDir
	cancel, done := s.watchCancel, s.watchDone
	cmd, processDone := s.cmd, s.processDone
	workerPID, launcherPID := s.workerPID, s.launcherPID
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	// Never remove IPC files while the elevated worker or its PyInstaller
	// onefile bootloader can still be using them.
	if cmd != nil || processDone != nil || processIsRunning(workerPID) || processIsRunning(launcherPID) {
		return
	}
	s.mu.Lock()
	if s.watchDone == done {
		s.watchCancel, s.watchDone = nil, nil
	}
	s.workDir = ""
	s.outputDir = ""
	s.statusFile = ""
	s.stopFile = ""
	s.triggerFile = ""
	s.eventDir = ""
	s.processDone = nil
	s.workerPID, s.launcherPID = 0, 0
	s.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func waitForSelectorProcesses(ctx context.Context, deadline <-chan time.Time, pids ...int) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		running := false
		for _, pid := range pids {
			if processIsRunning(pid) {
				running = true
				break
			}
		}
		if !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return errors.New("shared screenshot selector or PyInstaller bootloader is still exiting; ownership retained")
		case <-ticker.C:
		}
	}
}
