package desktop

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type sceneMemoryDiagnosticsProvider interface {
	IsCollecting() bool
	RegisterPage(pageID, windowName, url, route, title, runtimeKind string) error
	UnregisterPage(pageID string) error
	RecordPageMemorySample(pageID, url, route string, heapAvailable bool, heapUsed, heapTotal, heapLimit uint64, domNodes, frameCount, resourceCount int, frameJSON string) error
	RegisterOperation(pageID, operationID, name, source, operationType string, intervalMs int) error
	SetOperationScheduled(pageID, operationID string, scheduled bool) error
	RecordOperationEvents(events []MemoryInvestigationOperationEvent, droppedCount uint64) error
}

type sceneDiagnosticsPageRegistration struct {
	PageID string `json:"page_id"`
	WindowName string `json:"window_name"`
	URL string `json:"url"`
	Route string `json:"route"`
	Title string `json:"title"`
	RuntimeKind string `json:"runtime_kind"`
}

type sceneDiagnosticsPageSample struct {
	PageID string `json:"page_id"`
	URL string `json:"url"`
	Route string `json:"route"`
	HeapAvailable bool `json:"heap_available"`
	HeapUsed uint64 `json:"heap_used"`
	HeapTotal uint64 `json:"heap_total"`
	HeapLimit uint64 `json:"heap_limit"`
	DOMNodes int `json:"dom_nodes"`
	FrameCount int `json:"frame_count"`
	ResourceCount int `json:"resource_count"`
	FrameJSON string `json:"frame_json"`
}

type sceneDiagnosticsOperationRegistration struct {
	PageID string `json:"page_id"`
	OperationID string `json:"operation_id"`
	Name string `json:"name"`
	Source string `json:"source"`
	OperationType string `json:"operation_type"`
	IntervalMs int `json:"interval_ms"`
}

type sceneDiagnosticsOperationSchedule struct {
	PageID string `json:"page_id"`
	OperationID string `json:"operation_id"`
	Scheduled bool `json:"scheduled"`
}

type sceneDiagnosticsOperationBatch struct {
	Events []MemoryInvestigationOperationEvent `json:"events"`
	DroppedCount uint64 `json:"dropped_count"`
}

func (s *SceneService) SetMemoryInvestigationService(service sceneMemoryDiagnosticsProvider) {
	if s == nil { return }
	s.mu.Lock()
	s.memoryDiagnostics = service
	s.mu.Unlock()
}

func (s *SceneService) diagnosticsProvider() sceneMemoryDiagnosticsProvider {
	if s == nil { return nil }
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memoryDiagnostics
}

func (s *SceneService) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	provider := s.diagnosticsProvider()
	if provider == nil {
		http.Error(w, "memory investigation service is unavailable", http.StatusServiceUnavailable)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/api/diagnostics/") {
	case "status":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(struct {
			Collecting bool `json:"collecting"`
			ServerTime time.Time `json:"server_time"`
		}{Collecting: provider.IsCollecting(), ServerTime: time.Now()})
	case "page/register":
		var request sceneDiagnosticsPageRegistration
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.RegisterPage(request.PageID, request.WindowName, request.URL, request.Route, request.Title, request.RuntimeKind); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "page/unregister":
		var request struct { PageID string `json:"page_id"` }
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.UnregisterPage(request.PageID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "page/sample":
		var request sceneDiagnosticsPageSample
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.RecordPageMemorySample(request.PageID, request.URL, request.Route, request.HeapAvailable, request.HeapUsed, request.HeapTotal, request.HeapLimit, request.DOMNodes, request.FrameCount, request.ResourceCount, request.FrameJSON); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "operation/register":
		var request sceneDiagnosticsOperationRegistration
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.RegisterOperation(request.PageID, request.OperationID, request.Name, request.Source, request.OperationType, request.IntervalMs); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "operation/schedule":
		var request sceneDiagnosticsOperationSchedule
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.SetOperationScheduled(request.PageID, request.OperationID, request.Scheduled); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "operations":
		var request sceneDiagnosticsOperationBatch
		if !decodeSceneDiagnosticsJSON(w, r, &request) { return }
		if err := provider.RecordOperationEvents(request.Events, request.DroppedCount); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func decodeSceneDiagnosticsJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
