package desktop

import (
	"fmt"
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"regexp"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type ApplicationProcessMemorySnapshot struct {
	ProcessID uint32 `json:"process_id"`
	ParentProcessID uint32 `json:"parent_process_id"`
	Name string `json:"name"`
	WorkingSetBytes uint64 `json:"working_set_bytes"`
	PrivateBytes uint64 `json:"private_bytes"`
}

type ProcessMemorySnapshot struct {
	ProcessID uint32
	ProcessWorkingSetBytes uint64
	ProcessPrivateBytes uint64
	ApplicationProcessCount int
	ApplicationWorkingSetBytes uint64
	ApplicationPrivateBytes uint64
	ApplicationProcesses []ApplicationProcessMemorySnapshot
	WebView2ProcessCount int
	WebView2WorkingSetBytes uint64
	WebView2PrivateBytes uint64
}

type SystemMetricsSnapshot struct {
	ProcessID uint32 `json:"process_id"`
	ApplicationProcessCount int `json:"application_process_count"`
	ApplicationWorkingSetBytes uint64 `json:"application_working_set_bytes"`
	ApplicationPrivateBytes uint64 `json:"application_private_bytes"`
	ApplicationProcesses []ApplicationProcessMemorySnapshot `json:"application_processes"`
	ProcessWorkingSetBytes uint64 `json:"process_working_set_bytes"`
	ProcessWorkingSetPeakBytes uint64 `json:"process_working_set_peak_bytes"`
	ProcessPrivateBytes uint64 `json:"process_private_bytes"`
	ProcessPrivatePeakBytes uint64 `json:"process_private_peak_bytes"`
	WebView2ProcessCount int `json:"webview2_process_count"`
	WebView2WorkingSetBytes uint64 `json:"webview2_working_set_bytes"`
	WebView2WorkingSetPeakBytes uint64 `json:"webview2_working_set_peak_bytes"`
	WebView2PrivateBytes uint64 `json:"webview2_private_bytes"`
	WebView2PrivatePeakBytes uint64 `json:"webview2_private_peak_bytes"`
	MemoryBaselineReady bool `json:"memory_baseline_ready"`
	ProcessWorkingSetDeltaBytes int64 `json:"process_working_set_delta_bytes"`
	ProcessPrivateDeltaBytes int64 `json:"process_private_delta_bytes"`
	WebView2WorkingSetDeltaBytes int64 `json:"webview2_working_set_delta_bytes"`
	WebView2PrivateDeltaBytes int64 `json:"webview2_private_delta_bytes"`
	MemorySampleCount uint64 `json:"memory_sample_count"`
	LastMemorySampleAt time.Time `json:"last_memory_sample_at"`
	ProcessMemoryError string `json:"process_memory_error,omitempty"`
	UptimeSeconds int64 `json:"uptime_seconds"`
	GoHeapAllocBytes uint64 `json:"go_heap_alloc_bytes"`
	GoHeapSysBytes uint64 `json:"go_heap_sys_bytes"`
	GoTotalAllocBytes uint64 `json:"go_total_alloc_bytes"`
	Goroutines int `json:"goroutines"`
	CPUCount int `json:"cpu_count"`
	SystemCPUPercent float64 `json:"system_cpu_percent"`
	ProcessCPUPercent float64 `json:"process_cpu_percent"`
	CollectedAt time.Time `json:"collected_at"`
}

type MonitorLogEntry struct {
	Time string `json:"time"`
	Level string `json:"level"`
	Module string `json:"module"`
	Message string `json:"message"`
	Polling bool `json:"polling"`
}

// WebView2InstanceSnapshot describes a Wails window that hosts a WebView2 instance.
type WebView2InstanceSnapshot struct {
	Name string `json:"name"`
	Purpose string `json:"purpose"`
	Kind string `json:"kind"`
	Status string `json:"status"`
	Visible bool `json:"visible"`
	ProcessID uint32 `json:"process_id,omitempty"`
	WorkingSetBytes uint64 `json:"working_set_bytes,omitempty"`
	PrivateBytes uint64 `json:"private_bytes,omitempty"`
}

type FrontendHeartbeatSnapshot struct {
	LastSeenAt time.Time `json:"last_seen_at"`
	Stale bool `json:"stale"`
}

type MonitorService struct {
	startedAt time.Time
	frontendLogLimiter *logging.RateLimiter
	logger logging.Logger
	logDir string
	mu sync.Mutex
	webViewApp *application.App
	platformManager *platform.Manager
	lastCPUAt time.Time
	lastSystemTotal uint64
	lastSystemIdle uint64
	lastProcessTotal uint64
	lastFrontendHeartbeat time.Time
	frontendHeartbeatStale bool
	frontendHeartbeatStarted bool
	frontendMonitoringSuspended bool
	memoryBaselineReady bool
	processWorkingSetBaseline uint64
	processPrivateBaseline uint64
	webView2WorkingSetBaseline uint64
	webView2PrivateBaseline uint64
	processWorkingSetPeak uint64
	processPrivatePeak uint64
	webView2WorkingSetPeak uint64
	webView2PrivatePeak uint64
	memorySampleCount uint64
	lastMemorySampleAt time.Time
	memorySamplerStarted bool
	systemMetricsEmitter func(SystemMetricsSnapshot)
}

func NewMonitorService(logDir string, additionalLogDirs ...string) *MonitorService {
	return NewMonitorServiceWithPlatformManager(logDir, nil, additionalLogDirs...)
}

func NewMonitorServiceWithPlatformManager(logDir string, manager *platform.Manager, _ ...string) *MonitorService {
	return &MonitorService{startedAt: time.Now(), logDir: logDir, platformManager: manager, logger: logging.NewModuleLogger(nil, "monitor")}
}

// SetLogger installs the shared structured logging backend for monitor events.
func (s *MonitorService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.mu.Lock()
	s.logger = logging.WithModule(logger, "monitor")
	s.mu.Unlock()
}

func ConfigureMonitorServiceLogger(s *MonitorService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *MonitorService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "monitor") }
	logger.Info(fmt.Sprintf(format, args...))
}
func (s *MonitorService) warnf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "monitor") }
	logger.Warn(fmt.Sprintf(format, args...))
}
func (s *MonitorService) errorf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "monitor") }
	logger.Error(fmt.Sprintf(format, args...))
}

// AttachWebView2Monitoring supplies the live Wails window registry context.
func (s *MonitorService) AttachWebView2Monitoring(app *application.App) {
	if s == nil { return }
	s.mu.Lock()
	s.webViewApp = app
	s.mu.Unlock()
}

// GetWebView2Instances returns actual WebView2 processes and their OS memory usage.
// A process is not attributed to a window because WebView2 may share processes.
func (s *MonitorService) GetWebView2Instances() []WebView2InstanceSnapshot {
	if s == nil { return []WebView2InstanceSnapshot{} }
	s.mu.Lock()
	app, manager := s.webViewApp, s.platformManager
	s.mu.Unlock()

	// Keep the named WebView2 host windows in the inventory; these are the
	// page/window names users recognize, not Chromium subprocess role names.
	result := []WebView2InstanceSnapshot{
		{Name: "LiveHub-Main", Purpose: "主程序界面；音乐播放、HTMLAudio 与 Web Audio 音频链路运行在此 WebView2 中", Kind: "主窗口"},
		{Name: "LiveHub-Danmaku", Purpose: "弹幕透明展示与置顶窗口", Kind: "辅助窗口"},
		{Name: "LiveHub-Lyrics", Purpose: "桌面歌词展示；不负责播放歌曲", Kind: "辅助窗口"},
		{Name: "LiveHub-Bilibili", Purpose: "Bilibili 网页视频播放器", Kind: "辅助窗口"},
	}
	windowNames := []string{"main-window", "danmaku-overlay", "music-lyrics-overlay", "bilibili-webview-player"}
	for i, windowName := range windowNames {
		result[i].Status = "not_created"
		if app == nil { continue }
		window, ok := app.Window.GetByName(windowName)
		if !ok || window == nil { continue }
		result[i].Visible = window.IsVisible()
		if result[i].Visible { result[i].Status = "visible" } else { result[i].Status = "hidden" }
	}
	if manager != nil {
		for _, platform := range manager.Snapshot() {
			windowName := "simulator-" + platform.PlatformID
			item := WebView2InstanceSnapshot{
				Name: "LiveHub-" + strings.ToUpper(platform.PlatformID) + "-Simulator",
				Purpose: platform.PlatformID + " 互动事件模拟器", Kind: "辅助窗口", Status: "not_created",
			}
			if app != nil {
				if window, ok := app.Window.GetByName(windowName); ok && window != nil {
					item.Visible = window.IsVisible()
					if item.Visible { item.Status = "visible" } else { item.Status = "hidden" }
				}
			}
			result = append(result, item)
		}
	}

	// Append actual WebView2 OS processes with their real PID and memory.
	// Renderer-role rows are deliberately excluded from this inventory.
	processes, err := readWebView2ProcessSnapshots()
	if err == nil {
		for _, process := range processes {
			result = append(result, WebView2InstanceSnapshot{
				Name: fmt.Sprintf("WebView2-%d", process.ProcessID),
				Purpose: "WebView2 实际进程；PID 与内存来自 Windows 进程快照",
				Kind: "WebView2 进程", Status: "running", Visible: false,
				ProcessID: process.ProcessID, WorkingSetBytes: process.WorkingSetBytes,
				PrivateBytes: process.PrivateBytes,
			})
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Kind != result[j].Kind { return result[i].Kind == "主窗口" }
		if result[i].WorkingSetBytes != result[j].WorkingSetBytes { return result[i].WorkingSetBytes > result[j].WorkingSetBytes }
		return result[i].Name < result[j].Name
	})
	return result
}
// RecordFrontendHeartbeat records that the main frontend JavaScript event loop
// completed a scheduled callback. A missing heartbeat is diagnostic evidence,
// not proof that the native UI thread or WebView2 renderer is dead.
func (s *MonitorService) RecordFrontendHeartbeat() {
	if s == nil { return }
	now := time.Now()
	s.mu.Lock()
	wasStale := s.frontendHeartbeatStale
	first := !s.frontendHeartbeatStarted
	s.lastFrontendHeartbeat = now
	s.frontendHeartbeatStale = false
	s.frontendHeartbeatStarted = true
	s.mu.Unlock()
	if first {
		s.logf("frontend heartbeat: monitoring started")
	} else if wasStale {
		s.logf("frontend heartbeat: recovered after interruption")
	}
}

// GetFrontendHeartbeatSnapshot returns the last frontend heartbeat without
// treating a missing timestamp as a measured failure.
func (s *MonitorService) GetFrontendHeartbeatSnapshot() FrontendHeartbeatSnapshot {
	if s == nil { return FrontendHeartbeatSnapshot{} }
	s.mu.Lock()
	defer s.mu.Unlock()
	return FrontendHeartbeatSnapshot{LastSeenAt: s.lastFrontendHeartbeat, Stale: s.frontendHeartbeatStale}
}

// SetFrontendMonitoringSuspended pauses stale-heartbeat detection while the
// native main window is hidden or minimised, when WebView timers may be throttled.
// Resuming grants the frontend a fresh response window before it is marked stale.
func (s *MonitorService) SetFrontendMonitoringSuspended(suspended bool) {
	if s == nil { return }
	s.mu.Lock()
	changed := s.frontendMonitoringSuspended != suspended
	s.frontendMonitoringSuspended = suspended
	if changed && !suspended {
		if s.frontendHeartbeatStarted {
			s.lastFrontendHeartbeat = time.Now()
		} else {
			s.startedAt = time.Now()
		}
	}
	s.mu.Unlock()
	if changed {
		if suspended {
			s.logf("frontend heartbeat: stale detection suspended because main window is hidden or minimised")
		} else {
			s.logf("frontend heartbeat: stale detection resumed after main window became visible")
		}
	}
}

// StartFrontendHeartbeatWatchdog logs one warning when the main frontend stops
// reporting heartbeats and one recovery message when it resumes.
func (s *MonitorService) StartFrontendHeartbeatWatchdog(checkEvery, staleAfter time.Duration) {
	if s == nil { return }
	if checkEvery <= 0 { checkEvery = 15 * time.Second }
	if staleAfter <= checkEvery { staleAfter = 45 * time.Second }
	go func() {
		ticker := time.NewTicker(checkEvery)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			s.mu.Lock()
			lastSeen := s.lastFrontendHeartbeat
			lastActivity := s.startedAt
			if s.frontendHeartbeatStarted {
				lastActivity = lastSeen
			}
			alreadyStale := s.frontendHeartbeatStale
			suspended := s.frontendMonitoringSuspended
			if !suspended && !alreadyStale && !lastActivity.IsZero() && now.Sub(lastActivity) >= staleAfter {
				s.frontendHeartbeatStale = true
			}
			becameStale := !suspended && !alreadyStale && s.frontendHeartbeatStale
			s.mu.Unlock()
			if becameStale {
				if lastSeen.IsZero() {
					s.warnf("frontend heartbeat: STALE; no heartbeat received since application startup; threshold=%s; frontend may have failed to mount or renderer/event-loop may be unresponsive",
						staleAfter)
				} else {
					s.logf("frontend heartbeat: STALE; last_seen=%s; threshold=%s; renderer/event-loop unresponsive or page suspended",
						lastSeen.Format(time.RFC3339Nano), staleAfter)
				}
			}
		}
	}()
}

// WriteFrontendLog persists frontend console output and uncaught runtime errors
// through the same application logger used by the rest of the Go process.
func (s *MonitorService) WriteFrontendLog(level, message string) {
	if s == nil {
		return
	}
	level = strings.ToUpper(strings.TrimSpace(level))
	switch level {
	case "DEBUG", "INFO", "WARN", "ERROR":
	default:
		level = "INFO"
	}
	message = strings.TrimSpace(message)
	if message == "" { return }

	// The frontend sends a JSON envelope so module and polling context survive
	// the WebView bridge without inventing a second log format.
	var entry struct {
		Module string `json:"module"`
		Message string `json:"message"`
		Polling bool `json:"polling"`
	}
	if strings.HasPrefix(message, "{") && json.Unmarshal([]byte(message), &entry) == nil && strings.TrimSpace(entry.Message) != "" {
		message = entry.Message
	} else {
		entry.Module = "frontend"
	}
	message = strings.ReplaceAll(message, "\r", "")
	message = strings.ReplaceAll(message, "\n", "\\n")
	if len(message) > 32768 { message = message[:32768] + "…[truncated]" }
	s.mu.Lock()
	logger := s.logger
	s.mu.Unlock()
	if logger == nil { logger = logging.NewModuleLogger(nil, "frontend") }
	if entry.Module == "" { entry.Module = "frontend" }
	logger = logging.WithModule(logger, entry.Module)
	if entry.Polling { logger = logger.Polling() }
	switch level {
	case "DEBUG": logger.Debug(message, "source", "webview")
	case "WARN": logger.Warn(message, "source", "webview")
	case "ERROR": logger.Error(message, "source", "webview")
	default: logger.Info(message, "source", "webview")
	}
}

// AttachSystemMetricsEmitter connects the background sampler to the native renderer
// without adding a callback parameter to the Wails service binding surface.
func AttachSystemMetricsEmitter(s *MonitorService, emit func(SystemMetricsSnapshot)) {
	if s == nil { return }
	s.mu.Lock()
	s.systemMetricsEmitter = emit
	s.mu.Unlock()
	if emit != nil { emit(s.GetSystemMetrics()) }
}

func (s *MonitorService) publishSystemMetrics(snapshot SystemMetricsSnapshot) {
	s.mu.Lock()
	emit := s.systemMetricsEmitter
	s.mu.Unlock()
	if emit != nil { emit(snapshot) }
}

// StartSystemMetricsSampler keeps process-memory baselines and deltas current
// even when the real-time monitoring page is not open. The monitor service has
// the same lifetime as the desktop application.
func (s *MonitorService) StartSystemMetricsSampler(interval time.Duration) {
	if s == nil {
		return
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	s.mu.Lock()
	if s.memorySamplerStarted {
		s.mu.Unlock()
		return
	}
	s.memorySamplerStarted = true
	s.mu.Unlock()

	go func() {
		s.publishSystemMetrics(s.GetSystemMetrics())
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			s.publishSystemMetrics(s.GetSystemMetrics())
		}
	}()
}

// GetSystemMetrics returns read-only Go runtime and process-lifetime metrics.
// It deliberately does not label Go heap allocation as total OS process memory.
func (s *MonitorService) GetSystemMetrics() SystemMetricsSnapshot {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	collectedAt := time.Now()
	systemTotal, systemIdle, processTotal, cpuErr := readCPUSnapshot()
	processMemory, memoryErr := readProcessMemorySnapshot()
	systemCPUPercent, processCPUPercent := 0.0, 0.0
	if s != nil {
		s.mu.Lock()
		if cpuErr == nil && !s.lastCPUAt.IsZero() {
			elapsed := collectedAt.Sub(s.lastCPUAt).Seconds()
			if elapsed > 0 && systemTotal >= s.lastSystemTotal && systemIdle >= s.lastSystemIdle && processTotal >= s.lastProcessTotal {
				totalDelta := systemTotal - s.lastSystemTotal
				idleDelta := systemIdle - s.lastSystemIdle
				if totalDelta > 0 && idleDelta <= totalDelta {
					systemCPUPercent = float64(totalDelta-idleDelta) / float64(totalDelta) * 100
				}
				processDelta := processTotal - s.lastProcessTotal
				processCPUPercent = float64(processDelta) / (elapsed * 10_000_000 * float64(runtime.NumCPU())) * 100
				if processCPUPercent > 100 { processCPUPercent = 100 }
				if processCPUPercent < 0 { processCPUPercent = 0 }
			}
		}
		if cpuErr == nil {
			s.lastCPUAt = collectedAt
			s.lastSystemTotal, s.lastSystemIdle, s.lastProcessTotal = systemTotal, systemIdle, processTotal
		}
		if memoryErr == nil {
			if !s.memoryBaselineReady {
				s.memoryBaselineReady = true
				s.processWorkingSetBaseline = processMemory.ProcessWorkingSetBytes
				s.processPrivateBaseline = processMemory.ProcessPrivateBytes
				s.webView2WorkingSetBaseline = processMemory.WebView2WorkingSetBytes
				s.webView2PrivateBaseline = processMemory.WebView2PrivateBytes
			}
			if processMemory.ProcessWorkingSetBytes > s.processWorkingSetPeak { s.processWorkingSetPeak = processMemory.ProcessWorkingSetBytes }
			if processMemory.ProcessPrivateBytes > s.processPrivatePeak { s.processPrivatePeak = processMemory.ProcessPrivateBytes }
			if processMemory.WebView2WorkingSetBytes > s.webView2WorkingSetPeak { s.webView2WorkingSetPeak = processMemory.WebView2WorkingSetBytes }
			if processMemory.WebView2PrivateBytes > s.webView2PrivatePeak { s.webView2PrivatePeak = processMemory.WebView2PrivateBytes }
			s.memorySampleCount++
			if collectedAt.After(s.lastMemorySampleAt) { s.lastMemorySampleAt = collectedAt }
		}
		s.mu.Unlock()
	}
	startedAt := collectedAt
	if s != nil && !s.startedAt.IsZero() { startedAt = s.startedAt }
	metrics := SystemMetricsSnapshot{
		UptimeSeconds: int64(time.Since(startedAt).Seconds()),
		GoHeapAllocBytes: memory.HeapAlloc,
		GoHeapSysBytes: memory.HeapSys,
		GoTotalAllocBytes: memory.TotalAlloc,
		Goroutines: runtime.NumGoroutine(),
		CPUCount: runtime.NumCPU(),
		SystemCPUPercent: systemCPUPercent,
		ProcessCPUPercent: processCPUPercent,
		CollectedAt: collectedAt,
	}
	if memoryErr == nil {
		metrics.ProcessID = processMemory.ProcessID
		metrics.ApplicationProcessCount = processMemory.ApplicationProcessCount
		metrics.ApplicationWorkingSetBytes = processMemory.ApplicationWorkingSetBytes
		metrics.ApplicationPrivateBytes = processMemory.ApplicationPrivateBytes
		metrics.ApplicationProcesses = processMemory.ApplicationProcesses
		metrics.ProcessWorkingSetBytes = processMemory.ProcessWorkingSetBytes
		metrics.ProcessPrivateBytes = processMemory.ProcessPrivateBytes
		metrics.WebView2ProcessCount = processMemory.WebView2ProcessCount
		metrics.WebView2WorkingSetBytes = processMemory.WebView2WorkingSetBytes
		metrics.WebView2PrivateBytes = processMemory.WebView2PrivateBytes
		if s != nil {
			s.mu.Lock()
			metrics.MemoryBaselineReady = s.memoryBaselineReady
			metrics.ProcessWorkingSetDeltaBytes = int64(processMemory.ProcessWorkingSetBytes) - int64(s.processWorkingSetBaseline)
			metrics.ProcessPrivateDeltaBytes = int64(processMemory.ProcessPrivateBytes) - int64(s.processPrivateBaseline)
			metrics.WebView2WorkingSetDeltaBytes = int64(processMemory.WebView2WorkingSetBytes) - int64(s.webView2WorkingSetBaseline)
			metrics.WebView2PrivateDeltaBytes = int64(processMemory.WebView2PrivateBytes) - int64(s.webView2PrivateBaseline)
			metrics.ProcessWorkingSetPeakBytes = s.processWorkingSetPeak
			metrics.ProcessPrivatePeakBytes = s.processPrivatePeak
			metrics.WebView2WorkingSetPeakBytes = s.webView2WorkingSetPeak
			metrics.WebView2PrivatePeakBytes = s.webView2PrivatePeak
					metrics.MemorySampleCount = s.memorySampleCount
			metrics.LastMemorySampleAt = s.lastMemorySampleAt
			s.mu.Unlock()
		}
	} else {
		metrics.ProcessMemoryError = memoryErr.Error()
	}
	return metrics
}

// GetRecentLogs returns the newest entries across every configured log source.
func (s *MonitorService) GetRecentLogs(limit int) []MonitorLogEntry {
	if s == nil || strings.TrimSpace(s.logDir) == "" { return []MonitorLogEntry{} }
	if limit < 1 { limit = 100 }
	if limit > 500 { limit = 500 }
	var result []MonitorLogEntry
	for _, date := range s.GetLogDates() {
		for _, entry := range s.GetLogsByDate(date) {
			result = append(result, entry)
			if len(result) >= limit { return result }
		}
	}
	return result
}

// datedMonitorLogName accepts the active daily log and its numbered rotations.
var datedMonitorLogName = regexp.MustCompile(`^my-livehub-(\d{4}-\d{2}-\d{2})\.log(?:\.(\d+))?$`)

// GetLogDates returns all available log dates in descending order across sources.
func (s *MonitorService) GetLogDates() []string {
	if s == nil || strings.TrimSpace(s.logDir) == "" { return []string{} }
	entries, err := os.ReadDir(s.logDir)
	if err != nil { return []string{} }
	seen := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() { continue }
		match := datedMonitorLogName.FindStringSubmatch(entry.Name())
		if len(match) == 3 { if _, err := time.Parse("2006-01-02", match[1]); err == nil { seen[match[1]] = struct{}{} } }
	}
	dates := make([]string, 0, len(seen))
	for date := range seen { dates = append(dates, date) }
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates
}

// GetLogsByDate reads only the shared application log file and its rotations.
func (s *MonitorService) GetLogsByDate(date string) []MonitorLogEntry {
	if s == nil || strings.TrimSpace(s.logDir) == "" { return []MonitorLogEntry{} }
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil || parsed.Format("2006-01-02") != date { return []MonitorLogEntry{} }
	files, err := filepath.Glob(filepath.Join(s.logDir, "my-livehub-"+date+".log*"))
	if err != nil { return []MonitorLogEntry{} }
	result := make([]MonitorLogEntry, 0)
	for _, file := range filterAndSortDatedLogFiles(files, date) { result = appendMonitorLogFile(result, file) }
	sort.SliceStable(result, func(i, j int) bool { return monitorLogEntryTime(result[i]).After(monitorLogEntryTime(result[j])) })
	return result
}

func appendMonitorLogFile(entries []MonitorLogEntry, path string) []MonitorLogEntry {
	file, err := os.Open(path)
	if err != nil { return entries }
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() { if entry, ok := parseMonitorLogLine(scanner.Text()); ok { entries = append(entries, entry) } }
	return entries
}

func filterAndSortDatedLogFiles(files []string, date string) []string {
	valid := make([]string, 0, len(files))
	for _, path := range files {
		match := datedMonitorLogName.FindStringSubmatch(filepath.Base(path))
		if len(match) == 3 && match[1] == date {
			valid = append(valid, path)
		}
	}
	sort.Slice(valid, func(i, j int) bool {
		left := datedMonitorLogName.FindStringSubmatch(filepath.Base(valid[i]))
		right := datedMonitorLogName.FindStringSubmatch(filepath.Base(valid[j]))
		leftRotation, rightRotation := 0, 0
		if left[2] != "" { leftRotation, _ = strconv.Atoi(left[2]) }
		if right[2] != "" { rightRotation, _ = strconv.Atoi(right[2]) }
		return leftRotation > rightRotation
	})
	return valid
}

func parseMonitorLogLine(raw string) (MonitorLogEntry, bool) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return MonitorLogEntry{}, false
	}

	// The unified logger writes slog JSON. Preserve its structured metadata
	// instead of treating the complete JSON object as an INFO message.
	if strings.HasPrefix(line, "{") {
		var record struct {
			Time string `json:"time"`
			Level string `json:"level"`
			Module string `json:"module"`
			Message string `json:"msg"`
			Polling bool `json:"polling"`
		}
		if err := json.Unmarshal([]byte(line), &record); err == nil && record.Message != "" {
			level := strings.ToUpper(strings.TrimSpace(record.Level))
			switch level {
			case "DEBUG", "INFO", "WARN", "ERROR":
			default:
				level = "INFO"
			}
			return MonitorLogEntry{
				Time: record.Time, Level: level, Module: record.Module,
				Message: record.Message, Polling: record.Polling,
			}, true
		}
	}

	stamp, message := "", line
	header := line
	if strings.HasPrefix(line, "time=") {
		// slog TextHandler writes level as a dedicated header field before msg=.
		if messageStart := strings.Index(line, " msg="); messageStart >= 0 {
			header = line[:messageStart]
			message = strings.TrimSpace(line[messageStart+1:])
		}
		if end := strings.IndexByte(strings.TrimPrefix(line, "time="), ' '); end > 0 {
			stamp = strings.TrimPrefix(line, "time=")[:end]
		}
	} else if len(line) >= 19 {
		stamp = line[:19]
		if len(line) > 20 && line[19] == '.' {
			if end := strings.IndexByte(line[19:], ' '); end > 0 {
				stamp = line[:19+end]
			}
		}
		message = strings.TrimSpace(line[len(stamp):])
		header = message
	}

	level := "INFO"
	lowerHeader := strings.ToLower(header)
	switch {
	case hasLogLevelField(lowerHeader, "error") || strings.HasPrefix(lowerHeader, "[error]") || strings.HasPrefix(lowerHeader, "error:"):
		level = "ERROR"
	case hasLogLevelField(lowerHeader, "warn") || strings.HasPrefix(lowerHeader, "[warn]") || strings.HasPrefix(lowerHeader, "[warning]") || strings.HasPrefix(lowerHeader, "warning:"):
		level = "WARN"
	case hasLogLevelField(lowerHeader, "debug") || strings.HasPrefix(lowerHeader, "[debug]") || strings.HasPrefix(lowerHeader, "debug:"):
		level = "DEBUG"
	}
	return MonitorLogEntry{Time: stamp, Level: level, Message: message}, true
}

func hasLogLevelField(header, level string) bool {
	for _, field := range strings.Fields(header) {
		if field == "level="+level {
			return true
		}
	}
	return false
}

func monitorLogEntryTime(entry MonitorLogEntry) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006/01/02 15:04:05.999999", "2006/01/02 15:04:05", "2006-01-02 15:04:05.999999", "2006-01-02 15:04:05"} {
		if parsed, err := time.ParseInLocation(layout, entry.Time, time.Local); err == nil { return parsed }
	}
	return time.Time{}
}
