package desktop

import (
	"context"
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
	WindowID uint `json:"window_id,omitempty"`
	WebViewInstanceID string `json:"webview_instance_id,omitempty"`
	ProcessKind string `json:"process_kind,omitempty"`
	MappingSource string `json:"mapping_source,omitempty"`
	HWND string `json:"hwnd"`
	ChildHWND string `json:"child_hwnd"`
	ChildClass string `json:"child_class"`
	Evidence string `json:"evidence"`
}

type MemoryInvestigationFrameAssociation struct {
	PageID string `json:"page_id,omitempty"`
	FrameID string `json:"frame_id,omitempty"`
	WebViewFrameID string `json:"webview_frame_id,omitempty"`
	ParentWebViewFrameID string `json:"parent_webview_frame_id,omitempty"`
	WindowID uint `json:"window_id,omitempty"`
	Name string `json:"name"`
	URL string `json:"url"`
	Kind string `json:"kind,omitempty"`
	MappingStatus string `json:"mapping_status"`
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
	MappingError string `json:"mapping_error,omitempty"`
	AssociatedPageIDs []string `json:"associated_page_ids,omitempty"`
	AssociatedPageMappingStatus string `json:"associated_page_mapping_status,omitempty"`
	AssociatedFrames []MemoryInvestigationFrameAssociation `json:"associated_frames,omitempty"`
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
	ConfirmedMappingCount int `json:"confirmed_mapping_count"`
	SharedMappingCount int `json:"shared_mapping_count"`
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

func (s *MemoryInvestigationService) RegisterPageForCurrentWindow(ctx context.Context, pageID, url, route, title, runtimeKind string) error {
	if s == nil {
		return errors.New("memory investigation service is unavailable")
	}
	var window application.Window
	var ok bool
	if ctx != nil {
		window, ok = ctx.Value(application.WindowKey).(application.Window)
	}
	if !ok || window == nil {
		mappingErr := errors.New("Wails caller window context is unavailable; page-to-window mapping was not recorded")
		if err := s.RegisterPage(pageID, "", url, route, title, runtimeKind); err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if page := s.pages[pageID]; page != nil {
			page.WindowMappingStatus = "failed"
			page.WindowMappingError = mappingErr.Error()
			if s.state == "collecting" {
				if err := s.writeRecordLocked(memoryInvestigationRecord{
					RecordType: "page_window_mapping_failed", SchemaVersion: memoryInvestigationSchemaVersion,
					SessionID: s.sessionID, RecordedAt: time.Now(), Page: copyMemoryPage(page), Error: mappingErr.Error(),
				}); err != nil {
					return s.failMemoryInvestigationLocked(err)
				}
			}
		}
		return mappingErr
	}
	windowName, windowID := window.Name(), window.ID()
	var windowHWND uintptr
	application.InvokeSync(func() { windowHWND = uintptr(window.NativeWindow()) })
	if err := s.RegisterPage(pageID, windowName, url, route, title, runtimeKind); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	page := s.pages[pageID]
	if page == nil {
		return errors.New("registered page disappeared before window mapping")
	}
	page.WindowID = windowID
	page.WindowHWND = fmt.Sprintf("0x%X", windowHWND)
	page.WebViewInstanceID = fmt.Sprintf("%s:%d", windowName, windowID)
	page.WindowMappingStatus = "confirmed"
	page.WindowMappingError = ""
	page.LastSeenAt = time.Now()
	if s.state == "collecting" {
		if err := s.writeRecordLocked(memoryInvestigationRecord{
			RecordType: "page_window_mapped", SchemaVersion: memoryInvestigationSchemaVersion,
			SessionID: s.sessionID, RecordedAt: page.LastSeenAt, Page: copyMemoryPage(page),
		}); err != nil {
			return s.failMemoryInvestigationLocked(err)
		}
	}
	return nil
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
	s.applyPageWindowAssociationsLocked(processes)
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

func (s *MemoryInvestigationService) applyPageWindowAssociationsLocked(processes []MemoryInvestigationProcess) {
	for index := range processes {
		process := &processes[index]
		process.AssociatedPageIDs = process.AssociatedPageIDs[:0]
		process.AssociatedPageMappingStatus = "unmapped"
		pageMappingHasConfirmed, pageMappingHasCandidate, pageMappingAmbiguous := false, false, false
		frames := append([]MemoryInvestigationFrameAssociation(nil), process.AssociatedFrames...)
		process.AssociatedFrames = process.AssociatedFrames[:0]
		seenPages := make(map[string]struct{})
		for _, candidate := range process.WindowCandidates {
			if candidate.WindowID == 0 { continue }
			activePages := make([]*MemoryInvestigationPageSnapshot, 0, 1)
			for _, page := range s.pages {
				if page.WindowID == candidate.WindowID && page.Status == "active" {
					activePages = append(activePages, page)
				}
			}
			if len(activePages) > 1 { pageMappingAmbiguous = true }
			if len(activePages) == 1 {
				if candidate.WebViewInstanceID != "" { pageMappingHasConfirmed = true } else { pageMappingHasCandidate = true }
			}
			for _, page := range activePages {
				if _, exists := seenPages[page.PageID]; !exists {
					seenPages[page.PageID] = struct{}{}
					process.AssociatedPageIDs = append(process.AssociatedPageIDs, page.PageID)
				}
			}
			if candidate.WebViewInstanceID == "" {
				for _, page := range activePages {
					process.AssociatedFrames = append(process.AssociatedFrames, MemoryInvestigationFrameAssociation{
						PageID: page.PageID, WindowID: candidate.WindowID,
						FrameID: "top", Name: "top document", URL: page.URL,
						MappingStatus: "window_scoped_candidate",
					})
					for _, frame := range page.Frames {
						process.AssociatedFrames = append(process.AssociatedFrames, MemoryInvestigationFrameAssociation{
							PageID: page.PageID, WindowID: candidate.WindowID,
							FrameID: frame.FrameID, Name: frame.Name, URL: frame.URL,
							MappingStatus: "window_scoped_candidate",
						})
					}
				}
			}
		}
		for _, frame := range frames {
			activePages := make([]*MemoryInvestigationPageSnapshot, 0, 1)
			for _, page := range s.pages {
				if page.WindowID == frame.WindowID && page.Status == "active" {
					activePages = append(activePages, page)
				}
			}
			if frame.WebViewFrameID == "" {
				if len(activePages) == 1 {
					frame.PageID = activePages[0].PageID
					frame.MappingStatus = "page_confirmed_frame_id_unavailable"
				} else if len(activePages) > 1 {
					frame.MappingStatus = "ambiguous_page_match"
				} else {
					frame.MappingStatus = "webview_frame_id_unavailable"
				}
				process.AssociatedFrames = append(process.AssociatedFrames, frame)
				continue
			}
			matches := make([]struct {
				page *MemoryInvestigationPageSnapshot
				frame *MemoryInvestigationFrameSnapshot
			}, 0, 1)
			for _, page := range activePages {
				if frame.Kind == "main_frame" {
					if page.URL == frame.URL {
						matches = append(matches, struct {
							page *MemoryInvestigationPageSnapshot
							frame *MemoryInvestigationFrameSnapshot
						}{page: page})
					}
					continue
				}
				if frame.Kind != "iframe" { continue }
				for frameIndex := range page.Frames {
					pageFrame := &page.Frames[frameIndex]
					if pageFrame.URL != frame.URL { continue }
					if frame.Name != "" && pageFrame.Name != frame.Name { continue }
					matches = append(matches, struct {
						page *MemoryInvestigationPageSnapshot
						frame *MemoryInvestigationFrameSnapshot
					}{page: page, frame: pageFrame})
				}
			}
			if len(matches) == 1 {
				frame.PageID = matches[0].page.PageID
				if matches[0].frame != nil { frame.FrameID = matches[0].frame.FrameID }
				frame.MappingStatus = "confirmed"
				if _, exists := seenPages[frame.PageID]; !exists {
					seenPages[frame.PageID] = struct{}{}
					process.AssociatedPageIDs = append(process.AssociatedPageIDs, frame.PageID)
				}
			} else if len(matches) > 1 {
				if len(activePages) == 1 {
					frame.PageID = activePages[0].PageID
					frame.MappingStatus = "page_confirmed_dom_frame_ambiguous"
				} else {
					frame.MappingStatus = "ambiguous_page_or_frame_match"
				}
			} else if len(activePages) == 1 {
				frame.PageID = activePages[0].PageID
				frame.MappingStatus = "page_confirmed_frame_unmatched"
			} else if len(activePages) > 1 {
				frame.MappingStatus = "ambiguous_page_match"
			} else {
				frame.MappingStatus = "webview_frame_confirmed_page_unmatched"
			}
			process.AssociatedFrames = append(process.AssociatedFrames, frame)
		}
		sort.Strings(process.AssociatedPageIDs)
		switch {
		case pageMappingAmbiguous:
			process.AssociatedPageMappingStatus = "ambiguous"
		case len(process.AssociatedPageIDs) > 1:
			process.AssociatedPageMappingStatus = "shared"
		case pageMappingHasConfirmed:
			process.AssociatedPageMappingStatus = "confirmed"
		case pageMappingHasCandidate:
			process.AssociatedPageMappingStatus = "candidate"
		}
	}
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
		if err != nil { s.lastError = err.Error(); s.hasSnapshot = false } else { sampledAt := time.Now(); s.applyPageWindowAssociationsLocked(processes); s.applyProcessTrendsLocked(processes, sampledAt); s.latest = processes; s.lastSampleAt = sampledAt; s.hasSnapshot = true }
		s.mu.Unlock()
		s.sampleMu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := MemoryInvestigationSnapshot{
		State: s.state, SessionID: s.sessionID, StartedAt: s.startedAt, LastSampleAt: s.lastSampleAt,
		SampleIntervalSeconds: 2, SampleCount: s.sampleCount, OutputPath: s.outputPath, LastError: s.lastError,
		Processes: copyMemoryInvestigationProcesses(s.latest),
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
		if process.MappingStatus == "confirmed" { snapshot.ConfirmedMappingCount++ }
		if process.MappingStatus == "shared" { snapshot.SharedMappingCount++ }
		if process.MappingStatus == "unmapped" || process.MappingStatus == "mapping_error" { snapshot.UnmappedCount++ }
	}
	if info, err := os.Stat(s.outputPath); err == nil { snapshot.OutputBytes = info.Size() }
	return snapshot
}

func newMemoryInvestigationSessionID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil { return "", fmt.Errorf("create memory investigation session ID: %w", err) }
	return hex.EncodeToString(raw[:]), nil
}
