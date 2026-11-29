package desktop

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const memoryInvestigationSchemaVersion = 2
const memoryInvestigationMaxFileBytes = 128 << 20

type MemoryInvestigationWindowCandidate struct {
	WindowName string `json:"window_name"`
	HWND string `json:"hwnd"`
	ChildHWND string `json:"child_hwnd"`
	ChildClass string `json:"child_class"`
	Evidence string `json:"evidence"`
}

type MemoryInvestigationProcess struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parent_pid"`
	ProcessKey string `json:"process_key"`
	ProcessType string `json:"process_type"`
	Executable string `json:"executable"`
	CommandLine string `json:"command_line,omitempty"`
	CommandLineError string `json:"command_line_error,omitempty"`
	ImagePathError string `json:"image_path_error,omitempty"`
	StartTimeError string `json:"start_time_error,omitempty"`
	StartTime time.Time `json:"start_time"`
	WorkingSetBytes uint64 `json:"working_set_bytes"`
	PrivateBytes uint64 `json:"private_bytes"`
	MemoryError string `json:"memory_error,omitempty"`
	InitialPrivateBytes uint64 `json:"initial_private_bytes"`
	PrivateDeltaBytes int64 `json:"private_delta_bytes"`
	RecentDeltaBytes int64 `json:"recent_delta_bytes"`
	PositiveGrowthSamples int `json:"positive_growth_samples"`
	GrowthDurationSeconds int64 `json:"growth_duration_seconds"`
	GrowthRateMBPerMinute float64 `json:"growth_rate_mb_per_minute"`
	GrowthWindowSamples int `json:"growth_window_samples"`
	GrowthWindowDeltaBytes int64 `json:"growth_window_delta_bytes"`
	TrendStatus string `json:"trend_status"`
	WindowCandidates []MemoryInvestigationWindowCandidate `json:"window_candidates"`
	MappingStatus string `json:"mapping_status"`
	SampledAt time.Time `json:"sampled_at"`
}

type MemoryInvestigationSnapshot struct {
	State string `json:"state"`
	SessionID string `json:"session_id,omitempty"`
	StartedAt time.Time `json:"started_at,omitempty"`
	LastSampleAt time.Time `json:"last_sample_at,omitempty"`
	DurationSeconds int64 `json:"duration_seconds"`
	SampleIntervalSeconds int `json:"sample_interval_seconds"`
	SampleCount uint64 `json:"sample_count"`
	ProcessCount int `json:"process_count"`
	RendererCount int `json:"renderer_count"`
	MappedCandidateCount int `json:"mapped_candidate_count"`
	UnmappedCount int `json:"unmapped_count"`
	OutputPath string `json:"output_path,omitempty"`
	OutputBytes int64 `json:"output_bytes"`
	LastError string `json:"last_error,omitempty"`
	Processes []MemoryInvestigationProcess `json:"processes"`
	Pages []MemoryInvestigationPageSnapshot `json:"pages"`
	Operations []MemoryInvestigationOperationSnapshot `json:"operations"`
	PageCount int `json:"page_count"`
	OperationCount int `json:"operation_count"`
	OperationEventsDropped uint64 `json:"operation_events_dropped"`
}

type memoryInvestigationRecord struct {
	RecordType string `json:"record_type"`
	SchemaVersion int `json:"schema_version"`
	SessionID string `json:"session_id"`
	RecordedAt time.Time `json:"recorded_at"`
	IntervalSeconds int `json:"interval_seconds,omitempty"`
	Processes []MemoryInvestigationProcess `json:"processes,omitempty"`
	Page *MemoryInvestigationPageSnapshot `json:"page,omitempty"`
	Operation *MemoryInvestigationOperationSnapshot `json:"operation,omitempty"`
	Pages []MemoryInvestigationPageSnapshot `json:"pages,omitempty"`
	Operations []MemoryInvestigationOperationSnapshot `json:"operations,omitempty"`
	OperationEvents []MemoryInvestigationOperationEvent `json:"operation_events,omitempty"`
	DroppedOperationEvents uint64 `json:"dropped_operation_events,omitempty"`
	Error string `json:"error,omitempty"`
}

type memoryProcessTrend struct {
	initial uint64
	previous uint64
	positiveCount int
	positiveSince time.Time
	points []memoryProcessPoint
}

type memoryProcessPoint struct { at time.Time; bytes uint64 }

type MemoryInvestigationService struct {
	mu sync.Mutex
	controlMu sync.Mutex
	sampleMu sync.Mutex
	trends map[string]*memoryProcessTrend
	app *application.App
	outputDir string
	state string
	sessionID string
	startedAt time.Time
	lastSampleAt time.Time
	sampleCount uint64
	latest []MemoryInvestigationProcess
	hasSnapshot bool
	pages map[string]*MemoryInvestigationPageSnapshot
	operations map[string]*MemoryInvestigationOperationSnapshot
	droppedOperationEvents uint64
	lastError string
	outputPath string
	file *os.File
	writer *bufio.Writer
	stop chan struct{}
	done chan struct{}
	stopOnce sync.Once
}

func NewMemoryInvestigationService(logDirectory string) *MemoryInvestigationService {
	return &MemoryInvestigationService{outputDir: filepath.Join(logDirectory, "memory-investigation"), state: "idle", trends: make(map[string]*memoryProcessTrend), pages: make(map[string]*MemoryInvestigationPageSnapshot), operations: make(map[string]*MemoryInvestigationOperationSnapshot)}
}

func (s *MemoryInvestigationService) AttachApplication(app *application.App) {
	if s == nil { return }
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

func (s *MemoryInvestigationService) Start() error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.mu.Lock()
	if s.state == "collecting" {
		s.mu.Unlock()
		return errors.New("memory investigation is already collecting")
	}
	if s.file != nil {
		s.mu.Unlock()
		return errors.New("stop the previous investigation session before starting another")
	}
	if err := os.MkdirAll(s.outputDir, 0o700); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("create memory investigation directory: %w", err)
	}
	sessionID, err := newMemoryInvestigationSessionID()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	now := time.Now()
	path := filepath.Join(s.outputDir, fmt.Sprintf("session-%s-%s.jsonl", now.Format("20060102-150405"), sessionID))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("create memory investigation file: %w", err)
	}
	s.sessionID, s.startedAt, s.lastSampleAt = sessionID, now, time.Time{}
	s.sampleCount, s.latest, s.lastError = 0, nil, ""
	s.hasSnapshot = false
	s.trends = make(map[string]*memoryProcessTrend)
	s.droppedOperationEvents = 0
	for _, page := range s.pages {
		page.heapBaselineReady, page.domBaselineReady = false, false
		page.HeapMetricsAvailable = false
		page.InitialJSHeapUsedBytes, page.JSHeapUsedBytes, page.JSHeapTotalBytes, page.JSHeapLimitBytes = 0, 0, 0, 0
		page.JSHeapDeltaBytes, page.RecentJSHeapDeltaBytes, page.previousJSHeapUsedBytes = 0, 0, 0
		page.InitialDOMNodeCount, page.DOMNodeCount, page.DOMNodeDelta = 0, 0, 0
		page.FrameCount, page.ResourceCount, page.LastSampleAt = 0, 0, time.Time{}
		page.Frames, page.FrameMetadataError = nil, ""
	}
	for _, operation := range s.operations {
		operation.ExecutionCount, operation.SuccessCount, operation.FailureCount = 0, 0, 0
		operation.RequestCount, operation.RequestFailureCount = 0, 0
		activeCount := operation.ActiveCount
		operation.ActiveCount, operation.MaxConcurrency = activeCount, activeCount
		operation.LastDurationMs, operation.LastRequestDurationMs = 0, 0
		operation.HeapMetricsAvailable = false
		operation.LastHeapBeforeBytes, operation.LastHeapAfterBytes, operation.LastHeapDeltaBytes = 0, 0, 0
		operation.HeapSampleCount, operation.HeapPositiveDeltaCount = 0, 0
		operation.HeapDeltaTotalBytes, operation.HeapPositiveDeltaTotalBytes = 0, 0
		operation.LastError, operation.LastRequestURL, operation.LastRequestMethod = "", "", ""
		if page := s.pages[operation.PageID]; page != nil && page.Status == "unmounted" {
			if operation.IsScheduled { operation.LastError = "页面卸载后仍有定时器注册" }
			if operation.ActiveCount > 0 { operation.LastError = "页面卸载时仍有操作正在执行" }
		}
		operation.LastStatusCode, operation.LastResponseBytes = 0, 0
		operation.LastResponseBytesKnown = false
		operation.LastStartedAt, operation.LastCompletedAt, operation.LastRequestAt, operation.LastEventAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	}
	s.outputPath, s.file, s.writer = path, file, bufio.NewWriterSize(file, 64*1024)
	s.stop, s.done, s.stopOnce = make(chan struct{}), make(chan struct{}), sync.Once{}
	s.state = "collecting"
	header := memoryInvestigationRecord{RecordType: "session_start", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: sessionID, RecordedAt: now, IntervalSeconds: 2, Pages: s.copyMemoryPagesLocked(), Operations: s.copyMemoryOperationsLocked()}
	if err := s.writeRecordLocked(header); err != nil {
		s.state, s.lastError = "error", err.Error()
		_ = s.writer.Flush()
		_ = s.file.Close()
		s.file, s.writer = nil, nil
		close(s.done)
		s.mu.Unlock()
		return err
	}
	stop, done := s.stop, s.done
	s.mu.Unlock()
	go s.runSampler(stop, done)
	return nil
}

func (s *MemoryInvestigationService) runSampler(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	s.sample()
	for {
		select {
		case <-stop: return
		case <-ticker.C: s.sample()
		}
	}
}

func (s *MemoryInvestigationService) Stop() error {
	if s == nil { return nil }
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.mu.Lock()
	if (s.state == "idle" || s.state == "stopped") && s.file == nil {
		s.mu.Unlock()
		return nil
	}
	stop, done := s.stop, s.done
	if stop != nil { s.stopOnce.Do(func() { close(stop) }) }
	s.mu.Unlock()
	if done != nil { <-done }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer != nil {
		_ = s.writeRecordLocked(memoryInvestigationRecord{RecordType: "session_stop", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: time.Now()})
		if err := s.writer.Flush(); err != nil { s.lastError = err.Error() }
	}
	if s.file != nil {
		if err := s.file.Close(); err != nil && s.lastError == "" { s.lastError = err.Error() }
	}
	s.file, s.writer = nil, nil
	s.state = "stopped"
	return nil
}

func (s *MemoryInvestigationService) Pause() error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.mu.Lock()
	if s.state != "collecting" { s.mu.Unlock(); return errors.New("memory investigation is not collecting") }
	stop, done := s.stop, s.done
	s.stopOnce.Do(func() { close(stop) })
	s.mu.Unlock()
	<-done
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == "error" { return errors.New(s.lastError) }
	s.state = "paused"
	if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "session_pause", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: time.Now()}); err != nil {
		s.state, s.lastError = "error", err.Error()
		return err
	}
	return nil
}

func (s *MemoryInvestigationService) Resume() error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.mu.Lock()
	if s.state != "paused" || s.file == nil { s.mu.Unlock(); return errors.New("memory investigation is not paused") }
	s.stop, s.done, s.stopOnce = make(chan struct{}), make(chan struct{}), sync.Once{}
	s.state = "collecting"
	if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "session_resume", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: time.Now(), IntervalSeconds: 2}); err != nil {
		s.state, s.lastError = "error", err.Error()
		s.stopOnce.Do(func() { close(s.stop) })
		close(s.done)
		s.mu.Unlock()
		return err
	}
	stop, done := s.stop, s.done
	s.mu.Unlock()
	go s.runSampler(stop, done)
	return nil
}

func (s *MemoryInvestigationService) SampleNow() error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.mu.Lock()
	collecting := s.state == "collecting"
	s.mu.Unlock()
	if !collecting { return errors.New("start an investigation session before requesting an immediate sample") }
	return s.sample()
}

func (s *MemoryInvestigationService) sample() error {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	sampledAt := time.Now()
	processes, err := collectMemoryInvestigationProcesses(app, sampledAt)
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		if s.writer != nil {
			_ = s.writeRecordLocked(memoryInvestigationRecord{RecordType: "sample_error", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: sampledAt, Error: err.Error()})
		}
		s.mu.Unlock()
		return err
	}
	sort.Slice(processes, func(i, j int) bool { return processes[i].PID < processes[j].PID })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyProcessTrendsLocked(processes, sampledAt)
	s.latest = processes
	s.hasSnapshot = true
	s.lastSampleAt = sampledAt
	s.sampleCount++
	s.lastError = ""
	if s.writer != nil {
		if info, statErr := s.file.Stat(); statErr == nil && info.Size() >= memoryInvestigationMaxFileBytes {
			s.state = "error"
			s.lastError = fmt.Sprintf("采集文件达到 %d MB 上限，已停止写入以避免无限增长", memoryInvestigationMaxFileBytes>>20)
			s.stopOnce.Do(func() { close(s.stop) })
			return errors.New(s.lastError)
		}
		if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "process_sample", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: sampledAt, IntervalSeconds: 2, Processes: processes}); err != nil {
			s.lastError = err.Error()
			s.state = "error"
			s.stopOnce.Do(func() { close(s.stop) })
			return err
		}
	}
	return nil
}

func (s *MemoryInvestigationService) applyProcessTrendsLocked(processes []MemoryInvestigationProcess, sampledAt time.Time) {
	for i := range processes {
		process := &processes[i]
		if process.ProcessKey == "" { process.ProcessKey = fmt.Sprintf("%d:unknown", process.PID) }
		if process.MemoryError != "" {
			if trend := s.trends[process.ProcessKey]; trend != nil { trend.positiveCount = 0; trend.positiveSince = time.Time{} }
			process.TrendStatus = "sample_error"
			continue
		}
		if process.StartTimeError != "" {
			if trend := s.trends[process.ProcessKey]; trend != nil { trend.positiveCount = 0; trend.positiveSince = time.Time{} }
			process.TrendStatus = "identity_unverified"
			continue
		}
		trend := s.trends[process.ProcessKey]
		if trend == nil {
			trend = &memoryProcessTrend{initial: process.PrivateBytes, previous: process.PrivateBytes}
			s.trends[process.ProcessKey] = trend
		}
		process.InitialPrivateBytes = trend.initial
		process.PrivateDeltaBytes = int64(process.PrivateBytes) - int64(trend.initial)
		process.RecentDeltaBytes = int64(process.PrivateBytes) - int64(trend.previous)
		if process.RecentDeltaBytes > 0 {
			trend.positiveCount++
			if trend.positiveSince.IsZero() { trend.positiveSince = sampledAt }
		} else {
			trend.positiveCount = 0
			trend.positiveSince = time.Time{}
		}
		trend.previous = process.PrivateBytes
		trend.points = append(trend.points, memoryProcessPoint{at: sampledAt, bytes: process.PrivateBytes})
		if len(trend.points) > 30 { trend.points = append([]memoryProcessPoint(nil), trend.points[len(trend.points)-30:]...) }
		process.PositiveGrowthSamples = trend.positiveCount
		if !trend.positiveSince.IsZero() { process.GrowthDurationSeconds = int64(sampledAt.Sub(trend.positiveSince).Seconds()) }
		process.GrowthWindowSamples = len(trend.points)
		if len(trend.points) > 1 {
			first := trend.points[0]
			process.GrowthWindowDeltaBytes = int64(process.PrivateBytes) - int64(first.bytes)
			minutes := sampledAt.Sub(first.at).Minutes()
			if minutes > 0 { process.GrowthRateMBPerMinute = float64(process.GrowthWindowDeltaBytes) / 1048576 / minutes }
		}
		if len(trend.points) < 10 {
			process.TrendStatus = "insufficient_data"
		} else {
			positiveSteps := 0
			for j := 1; j < len(trend.points); j++ { if trend.points[j].bytes > trend.points[j-1].bytes { positiveSteps++ } }
			steps := len(trend.points)-1
			if process.GrowthWindowDeltaBytes >= 5*1048576 && positiveSteps*5 >= steps*4 {
				process.TrendStatus = "continuous_growth_candidate"
			} else {
				process.TrendStatus = "stable_or_fluctuating"
			}
		}
	}
}

func (s *MemoryInvestigationService) writeRecordLocked(record memoryInvestigationRecord) error {
	if s.writer == nil { return nil }
	if err := json.NewEncoder(s.writer).Encode(record); err != nil { return fmt.Errorf("write memory investigation record: %w", err) }
	return s.writer.Flush()
}

func (s *MemoryInvestigationService) GetSnapshot() MemoryInvestigationSnapshot {
	if s == nil { return MemoryInvestigationSnapshot{State: "unavailable"} }
	s.mu.Lock()
	needInitialSample := !s.hasSnapshot && s.app != nil
	app := s.app
	s.mu.Unlock()
	if needInitialSample {
		s.sampleMu.Lock()
		processes, err := collectMemoryInvestigationProcesses(app, time.Now())
		s.mu.Lock()
		if err != nil { s.lastError = err.Error(); s.hasSnapshot = false } else { sampledAt := time.Now(); s.applyProcessTrendsLocked(processes, sampledAt); s.latest = processes; s.lastSampleAt = sampledAt; s.hasSnapshot = true }
		s.mu.Unlock()
		s.sampleMu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := MemoryInvestigationSnapshot{
		State: s.state, SessionID: s.sessionID, StartedAt: s.startedAt, LastSampleAt: s.lastSampleAt,
		SampleIntervalSeconds: 2, SampleCount: s.sampleCount, OutputPath: s.outputPath, LastError: s.lastError,
		Processes: append([]MemoryInvestigationProcess(nil), s.latest...),
		Pages: s.copyMemoryPagesLocked(), Operations: s.copyMemoryOperationsLocked(), OperationEventsDropped: s.droppedOperationEvents,
	}
	if !s.startedAt.IsZero() {
		end := time.Now()
		if s.state != "collecting" && !s.lastSampleAt.IsZero() { end = s.lastSampleAt }
		snapshot.DurationSeconds = int64(end.Sub(s.startedAt).Seconds())
	}
	snapshot.PageCount, snapshot.OperationCount = len(snapshot.Pages), len(snapshot.Operations)
	for _, process := range s.latest {
		snapshot.ProcessCount++
		if process.ProcessType == "renderer" { snapshot.RendererCount++ }
		if process.MappingStatus == "candidate" || process.MappingStatus == "ambiguous" { snapshot.MappedCandidateCount++ }
		if process.MappingStatus == "unmapped" { snapshot.UnmappedCount++ }
	}
	if info, err := os.Stat(s.outputPath); err == nil { snapshot.OutputBytes = info.Size() }
	return snapshot
}

func newMemoryInvestigationSessionID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil { return "", fmt.Errorf("create memory investigation session ID: %w", err) }
	return hex.EncodeToString(raw[:]), nil
}
