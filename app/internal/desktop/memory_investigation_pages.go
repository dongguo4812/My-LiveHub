package desktop

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

const memoryInvestigationMaxRetainedPages = 100
const memoryInvestigationMaxRetainedOperations = 2000

type MemoryInvestigationFrameSnapshot struct {
	FrameID string `json:"frame_id"`
	Name string `json:"name"`
	Title string `json:"title,omitempty"`
	URL string `json:"url"`
}

type MemoryInvestigationPageSnapshot struct {
	PageID string `json:"page_id"`
	WindowName string `json:"window_name"`
	WindowID uint `json:"window_id,omitempty"`
	WindowHWND string `json:"window_hwnd,omitempty"`
	WebViewInstanceID string `json:"webview_instance_id,omitempty"`
	WindowMappingStatus string `json:"window_mapping_status,omitempty"`
	WindowMappingError string `json:"window_mapping_error,omitempty"`
	RuntimeKind string `json:"runtime_kind"`
	URL string `json:"url"`
	Route string `json:"route"`
	Title string `json:"title"`
	Status string `json:"status"`
	RegisteredAt time.Time `json:"registered_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	LastSampleAt time.Time `json:"last_sample_at"`
	HeapMetricsAvailable bool `json:"heap_metrics_available"`
	JSHeapUsedBytes uint64 `json:"js_heap_used_bytes"`
	JSHeapTotalBytes uint64 `json:"js_heap_total_bytes"`
	JSHeapLimitBytes uint64 `json:"js_heap_limit_bytes"`
	InitialJSHeapUsedBytes uint64 `json:"initial_js_heap_used_bytes"`
	JSHeapDeltaBytes int64 `json:"js_heap_delta_bytes"`
	RecentJSHeapDeltaBytes int64 `json:"recent_js_heap_delta_bytes"`
	heapBaselineReady bool
	previousJSHeapUsedBytes uint64
	DOMNodeCount int `json:"dom_node_count"`
	InitialDOMNodeCount int `json:"initial_dom_node_count"`
	DOMNodeDelta int `json:"dom_node_delta"`
	domBaselineReady bool
	FrameCount int `json:"frame_count"`
	ResourceCount int `json:"resource_count"`
	Frames []MemoryInvestigationFrameSnapshot `json:"frames"`
	FrameMetadataError string `json:"frame_metadata_error,omitempty"`
}

type MemoryInvestigationOperationSnapshot struct {
	OperationID string `json:"operation_id"`
	PageID string `json:"page_id"`
	Name string `json:"name"`
	Source string `json:"source"`
	OperationType string `json:"operation_type"`
	IntervalMs int `json:"interval_ms"`
	IsScheduled bool `json:"is_scheduled"`
	ExecutionCount uint64 `json:"execution_count"`
	SuccessCount uint64 `json:"success_count"`
	FailureCount uint64 `json:"failure_count"`
	ActiveCount int `json:"active_count"`
	MaxConcurrency int `json:"max_concurrency"`
	RequestCount uint64 `json:"request_count"`
	RequestFailureCount uint64 `json:"request_failure_count"`
	LastStartedAt time.Time `json:"last_started_at"`
	LastCompletedAt time.Time `json:"last_completed_at"`
	LastRequestAt time.Time `json:"last_request_at"`
	LastEventAt time.Time `json:"last_event_at"`
	LastDurationMs int64 `json:"last_duration_ms"`
	LastRequestDurationMs int64 `json:"last_request_duration_ms"`
	HeapMetricsAvailable bool `json:"heap_metrics_available"`
	LastHeapBeforeBytes uint64 `json:"last_heap_before_bytes"`
	LastHeapAfterBytes uint64 `json:"last_heap_after_bytes"`
	LastHeapDeltaBytes int64 `json:"last_heap_delta_bytes"`
	HeapSampleCount uint64 `json:"heap_sample_count"`
	HeapPositiveDeltaCount uint64 `json:"heap_positive_delta_count"`
	HeapDeltaTotalBytes int64 `json:"heap_delta_total_bytes"`
	HeapPositiveDeltaTotalBytes int64 `json:"heap_positive_delta_total_bytes"`
	LastError string `json:"last_error,omitempty"`
	LastRequestURL string `json:"last_request_url,omitempty"`
	LastRequestMethod string `json:"last_request_method,omitempty"`
	LastStatusCode int `json:"last_status_code"`
	LastResponseBytes int64 `json:"last_response_bytes"`
	LastResponseBytesKnown bool `json:"last_response_bytes_known"`
}

type MemoryInvestigationOperationEvent struct {
	PageID string `json:"page_id"`
	OperationID string `json:"operation_id"`
	Name string `json:"name,omitempty"`
	Source string `json:"source,omitempty"`
	OperationType string `json:"operation_type,omitempty"`
	EventType string `json:"event_type"`
	IntervalMs int `json:"interval_ms,omitempty"`
	TimestampUnixMs int64 `json:"timestamp_unix_ms"`
	ExecutionID string `json:"execution_id,omitempty"`
	DurationMs int64 `json:"duration_ms,omitempty"`
	Success bool `json:"success,omitempty"`
	Error string `json:"error,omitempty"`
	RequestURL string `json:"request_url,omitempty"`
	RequestMethod string `json:"request_method,omitempty"`
	StatusCode int `json:"status_code,omitempty"`
	ResponseBytes int64 `json:"response_bytes,omitempty"`
	ResponseBytesKnown bool `json:"response_bytes_known,omitempty"`
	HeapMetricsAvailable bool `json:"heap_metrics_available,omitempty"`
	HeapBeforeBytes uint64 `json:"heap_before_bytes,omitempty"`
	HeapAfterBytes uint64 `json:"heap_after_bytes,omitempty"`
	HeapDeltaBytes int64 `json:"heap_delta_bytes,omitempty"`
}

func (s *MemoryInvestigationService) IsCollecting() bool {
	if s == nil { return false }
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == "collecting"
}

func (s *MemoryInvestigationService) RegisterPage(pageID, windowName, url, route, title, runtimeKind string) error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	pageID = strings.TrimSpace(pageID)
	if pageID == "" { return errors.New("page instance ID cannot be empty") }
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pages == nil { s.pages = make(map[string]*MemoryInvestigationPageSnapshot) }
	page := s.pages[pageID]
	if page != nil && page.Status == "unmounted" { return nil }
	if page == nil {
		page = &MemoryInvestigationPageSnapshot{PageID: pageID, RegisteredAt: now, Frames: []MemoryInvestigationFrameSnapshot{}}
		s.pages[pageID] = page
	}
	page.WindowName, page.URL, page.Route, page.Title = windowName, url, route, title
	page.RuntimeKind, page.Status, page.LastSeenAt = runtimeKind, "active", now
	if s.state == "collecting" {
		if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "page_registered", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, Page: copyMemoryPage(page)}); err != nil { return s.failMemoryInvestigationLocked(err) }
	}
	s.pruneMemoryInvestigationHistoryLocked()
	return nil
}

func (s *MemoryInvestigationService) UnregisterPage(pageID string) error {
	if s == nil { return nil }
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	page := s.pages[pageID]
	if page == nil {
		page = &MemoryInvestigationPageSnapshot{PageID: pageID, Status: "unmounted", RegisteredAt: now, LastSeenAt: now, Frames: []MemoryInvestigationFrameSnapshot{}}
		s.pages[pageID] = page
	}
	page.Status, page.LastSeenAt = "unmounted", now
	for _, operation := range s.operations {
		if operation.PageID == pageID {
			if operation.IsScheduled { operation.LastError = "页面卸载后仍有定时器注册" }
			if operation.ActiveCount > 0 { operation.LastError = "页面卸载时仍有操作正在执行" }
		}
	}
	if s.state == "collecting" {
		if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "page_unregistered", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, Page: copyMemoryPage(page), Operations: s.copyMemoryOperationsLocked()}); err != nil { return s.failMemoryInvestigationLocked(err) }
	}
	s.pruneMemoryInvestigationHistoryLocked()
	return nil
}

func (s *MemoryInvestigationService) RecordPageMemorySample(pageID, url, route string, heapAvailable bool, heapUsed, heapTotal, heapLimit uint64, domNodes, frameCount, resourceCount int, frameJSON string) error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	now := time.Now()
	var frames []MemoryInvestigationFrameSnapshot
	var frameParseError string
	if strings.TrimSpace(frameJSON) != "" {
		if err := json.Unmarshal([]byte(frameJSON), &frames); err != nil { frameParseError = err.Error() }
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != "collecting" { return nil }
	page := s.pages[pageID]
	if page != nil && page.Status == "unmounted" { return nil }
	if page == nil {
		page = &MemoryInvestigationPageSnapshot{PageID: pageID, RuntimeKind: "unknown", Status: "active", RegisteredAt: now}
		s.pages[pageID] = page
	}
	page.URL, page.Route = url, route
	page.LastSeenAt, page.LastSampleAt = now, now
	page.HeapMetricsAvailable = heapAvailable
	if heapAvailable {
		if !page.heapBaselineReady {
			page.InitialJSHeapUsedBytes, page.previousJSHeapUsedBytes = heapUsed, heapUsed
			page.heapBaselineReady = true
		}
		page.JSHeapDeltaBytes = int64(heapUsed) - int64(page.InitialJSHeapUsedBytes)
		page.RecentJSHeapDeltaBytes = int64(heapUsed) - int64(page.previousJSHeapUsedBytes)
		page.previousJSHeapUsedBytes = heapUsed
		page.JSHeapUsedBytes, page.JSHeapTotalBytes, page.JSHeapLimitBytes = heapUsed, heapTotal, heapLimit
	}
	if !page.domBaselineReady {
		page.InitialDOMNodeCount = domNodes
		page.domBaselineReady = true
	}
	page.DOMNodeDelta = domNodes - page.InitialDOMNodeCount
	page.DOMNodeCount, page.FrameCount, page.ResourceCount = domNodes, frameCount, resourceCount
	page.Frames, page.FrameMetadataError = frames, frameParseError
	if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "page_sample", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, Page: copyMemoryPage(page)}); err != nil { return s.failMemoryInvestigationLocked(err) }
	return nil
}

func (s *MemoryInvestigationService) RegisterOperation(pageID, operationID, name, source, operationType string, intervalMs int) error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	operationID = strings.TrimSpace(operationID)
	if operationID == "" { return errors.New("operation ID cannot be empty") }
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if page := s.pages[pageID]; page != nil && page.Status == "unmounted" { return nil }
	if s.operations == nil { s.operations = make(map[string]*MemoryInvestigationOperationSnapshot) }
	operation := s.operations[operationID]
	if operation == nil {
		operation = &MemoryInvestigationOperationSnapshot{OperationID: operationID, PageID: pageID}
		s.operations[operationID] = operation
	}
	operation.PageID, operation.Name, operation.Source = pageID, name, source
	if operationType == "" { operationType = "interval" }
	scheduled := operation.IsScheduled
	if operationType == "interval" {
		scheduled = true
	} else if operation.LastEventAt.IsZero() {
		scheduled = false
	}
	operation.OperationType, operation.IntervalMs, operation.IsScheduled, operation.LastEventAt = operationType, intervalMs, scheduled, now
	if s.state == "collecting" {
		if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "operation_registered", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, Operation: copyMemoryOperation(operation)}); err != nil { return s.failMemoryInvestigationLocked(err) }
	}
	s.pruneMemoryInvestigationHistoryLocked()
	return nil
}

func (s *MemoryInvestigationService) SetOperationScheduled(pageID, operationID string, scheduled bool) error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if page := s.pages[pageID]; page != nil && page.Status == "unmounted" && scheduled { return nil }
	if s.operations == nil { s.operations = make(map[string]*MemoryInvestigationOperationSnapshot) }
	operation := s.operations[operationID]
	if operation == nil {
		operation = &MemoryInvestigationOperationSnapshot{OperationID: operationID, PageID: pageID}
		s.operations[operationID] = operation
	}
	operation.PageID, operation.IsScheduled, operation.LastEventAt = pageID, scheduled, now
	if !scheduled && operation.LastError == "页面卸载后仍有定时器注册" { operation.LastError = "" }
	eventType := "stopped"
	if scheduled { eventType = "scheduled" }
	if s.state == "collecting" {
		if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "operation_schedule", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, OperationEvents: []MemoryInvestigationOperationEvent{{PageID: pageID, OperationID: operationID, EventType: eventType, TimestampUnixMs: now.UnixMilli()}}}); err != nil { return s.failMemoryInvestigationLocked(err) }
	}
	s.pruneMemoryInvestigationHistoryLocked()
	return nil
}

func (s *MemoryInvestigationService) RecordOperationEvents(events []MemoryInvestigationOperationEvent, droppedCount uint64) error {
	if s == nil { return errors.New("memory investigation service is unavailable") }
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != "collecting" { return nil }
	for _, event := range events {
		if event.OperationID == "" { continue }
		operation := s.operations[event.OperationID]
		if operation == nil {
			operation = &MemoryInvestigationOperationSnapshot{OperationID: event.OperationID, PageID: event.PageID, Name: event.Name, Source: event.Source, OperationType: event.OperationType}
			s.operations[event.OperationID] = operation
		}
		if event.PageID != "" { operation.PageID = event.PageID }
		if event.Name != "" { operation.Name = event.Name }
		if event.Source != "" { operation.Source = event.Source }
		if event.OperationType != "" { operation.OperationType = event.OperationType }
		at := now
		if event.TimestampUnixMs > 0 { at = time.UnixMilli(event.TimestampUnixMs) }
		operation.LastEventAt = at
		switch event.EventType {
		case "started":
			operation.ExecutionCount++
			operation.ActiveCount++
			if operation.ActiveCount > operation.MaxConcurrency { operation.MaxConcurrency = operation.ActiveCount }
			operation.LastStartedAt = at
		case "finished":
			if operation.ActiveCount > 0 { operation.ActiveCount-- }
			if operation.ActiveCount == 0 && operation.LastError == "页面卸载时仍有操作正在执行" {
				if operation.IsScheduled { operation.LastError = "页面卸载后仍有定时器注册" } else { operation.LastError = "" }
			}
			operation.LastCompletedAt = at
			operation.LastDurationMs = event.DurationMs
			operation.HeapMetricsAvailable = event.HeapMetricsAvailable
			operation.LastHeapBeforeBytes, operation.LastHeapAfterBytes, operation.LastHeapDeltaBytes = event.HeapBeforeBytes, event.HeapAfterBytes, event.HeapDeltaBytes
			if event.HeapMetricsAvailable {
				operation.HeapSampleCount++
				operation.HeapDeltaTotalBytes += event.HeapDeltaBytes
				if event.HeapDeltaBytes > 0 {
					operation.HeapPositiveDeltaCount++
					operation.HeapPositiveDeltaTotalBytes += event.HeapDeltaBytes
				}
			}
			if event.Success { operation.SuccessCount++ } else { operation.FailureCount++; operation.LastError = event.Error }
		case "request":
			operation.RequestCount++
			operation.LastRequestAt = at
			operation.LastRequestURL, operation.LastRequestMethod = event.RequestURL, event.RequestMethod
			operation.LastStatusCode, operation.LastResponseBytes = event.StatusCode, event.ResponseBytes
			operation.LastResponseBytesKnown, operation.LastRequestDurationMs = event.ResponseBytesKnown, event.DurationMs
			if !event.Success {
				operation.RequestFailureCount++
				if event.Error != "" { operation.LastError = event.Error }
			}
		case "stopped":
			operation.IsScheduled = false
			if operation.LastError == "页面卸载后仍有定时器注册" { operation.LastError = "" }
		case "scheduled":
			operation.IsScheduled = true
		}
	}
	s.droppedOperationEvents += droppedCount
	if err := s.writeRecordLocked(memoryInvestigationRecord{RecordType: "operation_batch", SchemaVersion: memoryInvestigationSchemaVersion, SessionID: s.sessionID, RecordedAt: now, OperationEvents: events, DroppedOperationEvents: droppedCount}); err != nil { return s.failMemoryInvestigationLocked(err) }
	s.pruneMemoryInvestigationHistoryLocked()
	return nil
}

func (s *MemoryInvestigationService) pruneMemoryInvestigationHistoryLocked() {
	if len(s.pages) > memoryInvestigationMaxRetainedPages {
		type pageAge struct { id string; lastSeen time.Time }
		candidates := make([]pageAge, 0, len(s.pages))
		for id, page := range s.pages {
			if page.Status != "unmounted" { continue }
			hasLiveOperation := false
			for _, operation := range s.operations {
				if operation.PageID == id && (operation.IsScheduled || operation.ActiveCount > 0) { hasLiveOperation = true; break }
			}
			if !hasLiveOperation { candidates = append(candidates, pageAge{id: id, lastSeen: page.LastSeenAt}) }
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].lastSeen.Before(candidates[j].lastSeen) })
		for _, candidate := range candidates {
			if len(s.pages) <= memoryInvestigationMaxRetainedPages { break }
			delete(s.pages, candidate.id)
			for id, operation := range s.operations {
				if operation.PageID == candidate.id { delete(s.operations, id) }
			}
		}
	}
	if len(s.operations) > memoryInvestigationMaxRetainedOperations {
		type operationAge struct { id string; lastEvent time.Time }
		candidates := make([]operationAge, 0, len(s.operations))
		for id, operation := range s.operations {
			page := s.pages[operation.PageID]
			if !operation.IsScheduled && operation.ActiveCount == 0 && (page == nil || page.Status == "unmounted") { candidates = append(candidates, operationAge{id: id, lastEvent: operation.LastEventAt}) }
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].lastEvent.Before(candidates[j].lastEvent) })
		for _, candidate := range candidates {
			if len(s.operations) <= memoryInvestigationMaxRetainedOperations { break }
			delete(s.operations, candidate.id)
		}
	}
}

func (s *MemoryInvestigationService) failMemoryInvestigationLocked(err error) error {
	s.lastError = err.Error()
	s.state = "error"
	if s.stop != nil { s.stopOnce.Do(func() { close(s.stop) }) }
	return err
}

func (s *MemoryInvestigationService) copyMemoryPagesLocked() []MemoryInvestigationPageSnapshot {
	result := make([]MemoryInvestigationPageSnapshot, 0, len(s.pages))
	for _, page := range s.pages { result = append(result, *copyMemoryPage(page)) }
	sort.Slice(result, func(i, j int) bool { return result[i].PageID < result[j].PageID })
	return result
}

func (s *MemoryInvestigationService) copyMemoryOperationsLocked() []MemoryInvestigationOperationSnapshot {
	result := make([]MemoryInvestigationOperationSnapshot, 0, len(s.operations))
	for _, operation := range s.operations { result = append(result, *copyMemoryOperation(operation)) }
	sort.Slice(result, func(i, j int) bool { return result[i].OperationID < result[j].OperationID })
	return result
}

func copyMemoryPage(value *MemoryInvestigationPageSnapshot) *MemoryInvestigationPageSnapshot {
	if value == nil { return nil }
	result := *value
	result.Frames = append([]MemoryInvestigationFrameSnapshot(nil), value.Frames...)
	return &result
}

func copyMemoryOperation(value *MemoryInvestigationOperationSnapshot) *MemoryInvestigationOperationSnapshot {
	if value == nil { return nil }
	result := *value
	return &result
}

func (s *MemoryInvestigationService) GetPagesAndOperations() ([]MemoryInvestigationPageSnapshot, []MemoryInvestigationOperationSnapshot) {
	if s == nil { return nil, nil }
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.copyMemoryPagesLocked(), s.copyMemoryOperationsLocked()
}
