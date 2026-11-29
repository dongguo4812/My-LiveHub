package desktop

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMemoryInvestigationTrendDetectsSustainedGrowth(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	start := time.Now()
	const megabyte = uint64(1024 * 1024)
	var latest MemoryInvestigationProcess
	for i := uint64(0); i < 10; i++ {
		processes := []MemoryInvestigationProcess{{
			PID: 42, ProcessKey: "42:created-at-1", PrivateBytes: 20*megabyte + i*megabyte,
		}}
		service.applyProcessTrendsLocked(processes, start.Add(time.Duration(i*2)*time.Second))
		latest = processes[0]
	}
	if latest.TrendStatus != "continuous_growth_candidate" {
		t.Fatalf("expected sustained growth candidate, got %q", latest.TrendStatus)
	}
	if latest.PrivateDeltaBytes != int64(9*megabyte) {
		t.Fatalf("expected baseline delta of 9 MB, got %d", latest.PrivateDeltaBytes)
	}
	if latest.PositiveGrowthSamples != 9 {
		t.Fatalf("expected 9 consecutive positive changes, got %d", latest.PositiveGrowthSamples)
	}
}

func TestMemoryInvestigationTrendDoesNotTreatSinglePeakAsContinuousGrowth(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	start := time.Now()
	const megabyte = uint64(1024 * 1024)
	values := []uint64{10, 10, 10, 20, 10, 10, 10, 10, 10, 10}
	var latest MemoryInvestigationProcess
	for i, value := range values {
		processes := []MemoryInvestigationProcess{{
			PID: 43, ProcessKey: "43:created-at-1", PrivateBytes: value * megabyte,
		}}
		service.applyProcessTrendsLocked(processes, start.Add(time.Duration(i*2)*time.Second))
		latest = processes[0]
	}
	if latest.TrendStatus != "stable_or_fluctuating" {
		t.Fatalf("single peak was incorrectly classified as sustained growth: %q", latest.TrendStatus)
	}
}

func TestMemoryInvestigationTrendSkipsUnverifiedProcessIdentity(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	processes := []MemoryInvestigationProcess{{PID: 89, ProcessKey: "89:unknown", PrivateBytes: 1234, StartTimeError: "access denied"}}
	service.applyProcessTrendsLocked(processes, time.Now())
	if processes[0].TrendStatus != "identity_unverified" || len(service.trends) != 0 {
		t.Fatalf("unverified PID lifetime was included in growth analysis: %#v", processes[0])
	}
}

func TestMemoryInvestigationTrendSkipsFailedMemorySamples(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	processes := []MemoryInvestigationProcess{{PID: 88, ProcessKey: "88:unknown", PrivateBytes: 0, MemoryError: "access denied"}}
	service.applyProcessTrendsLocked(processes, time.Now())
	if processes[0].TrendStatus != "sample_error" || len(service.trends) != 0 {
		t.Fatalf("failed memory sample was incorrectly included in growth analysis: %#v", processes[0])
	}
}

func TestMemoryInvestigationTrendSeparatesReusedPIDByProcessKey(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	now := time.Now()
	oldProcess := []MemoryInvestigationProcess{{PID: 77, ProcessKey: "77:old-start", PrivateBytes: 100}}
	newProcess := []MemoryInvestigationProcess{{PID: 77, ProcessKey: "77:new-start", PrivateBytes: 900}}
	service.applyProcessTrendsLocked(oldProcess, now)
	service.applyProcessTrendsLocked(newProcess, now.Add(2*time.Second))
	if newProcess[0].PrivateDeltaBytes != 0 || newProcess[0].InitialPrivateBytes != 900 {
		t.Fatalf("reused PID inherited the previous process baseline: %#v", newProcess[0])
	}
}


func TestMemoryInvestigationPauseResumeAndStop(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	if err := service.Start(); err != nil { t.Fatalf("start investigation: %v", err) }
	if err := service.Pause(); err != nil { t.Fatalf("pause investigation: %v", err) }
	if got := service.GetSnapshot().State; got != "paused" { t.Fatalf("expected paused state, got %q", got) }
	if err := service.Resume(); err != nil { t.Fatalf("resume investigation: %v", err) }
	if err := service.Stop(); err != nil { t.Fatalf("stop investigation: %v", err) }
	snapshot := service.GetSnapshot()
	if snapshot.State != "stopped" { t.Fatalf("expected stopped state, got %q", snapshot.State) }
	data, err := os.ReadFile(snapshot.OutputPath)
	if err != nil { t.Fatalf("read session output: %v", err) }
	for _, record := range []string{`"record_type":"session_start"`, `"record_type":"session_pause"`, `"record_type":"session_resume"`, `"record_type":"session_stop"`} {
		if !strings.Contains(string(data), record) { t.Errorf("session output is missing %s", record) }
	}
}


func TestMemoryInvestigationRecordsPageAndOperationDiagnostics(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	if err := service.RegisterPage("page-1", "scene-renderer", "http://127.0.0.1:18765/scenes/main", "/scenes/main", "主场景", "scene-renderer"); err != nil {
		t.Fatalf("register page: %v", err)
	}
	if err := service.RegisterOperation("page-1", "scene.loadMusic", "音乐状态轮询", "SceneRendererView.vue::loadMusic", "interval", 500); err != nil {
		t.Fatalf("register operation: %v", err)
	}
	if err := service.Start(); err != nil {
		t.Fatalf("start investigation: %v", err)
	}
	if err := service.RecordPageMemorySample("page-1", "http://127.0.0.1:18765/scenes/main", "/scenes/main", true, 100, 200, 1000, 50, 1, 12, `[{"frame_id":"live2d-1","name":"Live2D","url":"http://127.0.0.1/frame"}]`); err != nil {
		t.Fatalf("record first page sample: %v", err)
	}
	if err := service.RecordPageMemorySample("page-1", "http://127.0.0.1:18765/scenes/main", "/scenes/main", true, 180, 240, 1000, 57, 2, 14, `[{"frame_id":"live2d-2","name":"Live2D 主模型","url":"http://127.0.0.1/live2d"}]`); err != nil {
		t.Fatalf("record second page sample: %v", err)
	}
	now := time.Now().UnixMilli()
	events := []MemoryInvestigationOperationEvent{
		{PageID: "page-1", OperationID: "scene.loadMusic", EventType: "started", TimestampUnixMs: now},
		{PageID: "page-1", OperationID: "scene.loadMusic", EventType: "request", RequestURL: "/api/music", RequestMethod: "GET", StatusCode: 200, ResponseBytes: 512, ResponseBytesKnown: true, DurationMs: 8, Success: true, TimestampUnixMs: now + 1},
		{PageID: "page-1", OperationID: "scene.loadMusic", EventType: "finished", DurationMs: 12, Success: true, HeapMetricsAvailable: true, HeapBeforeBytes: 100, HeapAfterBytes: 130, HeapDeltaBytes: 30, TimestampUnixMs: now + 2},
	}
	if err := service.RecordOperationEvents(events, 0); err != nil {
		t.Fatalf("record operation events: %v", err)
	}
	snapshot := service.GetSnapshot()
	if len(snapshot.Pages) != 1 || snapshot.PageCount != 1 {
		t.Fatalf("expected one registered page, got %#v", snapshot.Pages)
	}
	page := snapshot.Pages[0]
	if page.JSHeapDeltaBytes != 80 || page.RecentJSHeapDeltaBytes != 80 || page.DOMNodeDelta != 7 || page.FrameCount != 2 {
		t.Fatalf("page memory deltas or frame metadata were not recorded: %#v", page)
	}
	if len(page.Frames) != 1 || page.Frames[0].FrameID != "live2d-2" {
		t.Fatalf("latest frame metadata was not preserved: %#v", page.Frames)
	}
	if len(snapshot.Operations) != 1 {
		t.Fatalf("expected one tracked operation, got %#v", snapshot.Operations)
	}
	operation := snapshot.Operations[0]
	if operation.ExecutionCount != 1 || operation.SuccessCount != 1 || operation.RequestCount != 1 || operation.LastRequestURL != "/api/music" || operation.LastRequestDurationMs != 8 || !operation.HeapMetricsAvailable || operation.LastHeapDeltaBytes != 30 || operation.HeapSampleCount != 1 || operation.HeapPositiveDeltaCount != 1 || operation.HeapDeltaTotalBytes != 30 {
		t.Fatalf("operation execution/request metrics were not recorded: %#v", operation)
	}
	if err := service.Stop(); err != nil {
		t.Fatalf("stop investigation: %v", err)
	}
}


func TestMemoryInvestigationFlagsOperationsThatOutlivePageUnmount(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	if err := service.RegisterPage("page-leak", "main-webview", "http://localhost/#/music", "/music", "音乐播放", "wails-main-webview"); err != nil {
		t.Fatalf("register page: %v", err)
	}
	if err := service.RegisterOperation("page-leak", "page-leak:timer:1", "音乐轮询", "MusicView.vue:88", "interval", 1000); err != nil {
		t.Fatalf("register operation: %v", err)
	}
	if err := service.Start(); err != nil {
		t.Fatalf("start investigation: %v", err)
	}
	now := time.Now().UnixMilli()
	if err := service.RecordOperationEvents([]MemoryInvestigationOperationEvent{{PageID: "page-leak", OperationID: "page-leak:timer:1", EventType: "started", TimestampUnixMs: now}}, 0); err != nil {
		t.Fatalf("record operation start: %v", err)
	}
	if err := service.UnregisterPage("page-leak"); err != nil {
		t.Fatalf("unregister page: %v", err)
	}
	_, operations := service.GetPagesAndOperations()
	if len(operations) != 1 || operations[0].LastError != "页面卸载时仍有操作正在执行" {
		t.Fatalf("expected active operation to be flagged at unmount: %#v", operations)
	}
	if err := service.RecordOperationEvents([]MemoryInvestigationOperationEvent{{PageID: "page-leak", OperationID: "page-leak:timer:1", EventType: "finished", Success: true, TimestampUnixMs: now + 5}}, 0); err != nil {
		t.Fatalf("record operation finish: %v", err)
	}
	_, operations = service.GetPagesAndOperations()
	if operations[0].LastError != "页面卸载后仍有定时器注册" || operations[0].ActiveCount != 0 {
		t.Fatalf("expected remaining timer registration to remain visible after execution finished: %#v", operations[0])
	}
	if err := service.SetOperationScheduled("page-leak", "page-leak:timer:1", false); err != nil {
		t.Fatalf("record timer cleanup: %v", err)
	}
	_, operations = service.GetPagesAndOperations()
	if operations[0].LastError != "" || operations[0].IsScheduled {
		t.Fatalf("expected timer cleanup to clear the unmount warning: %#v", operations[0])
	}
	if err := service.Stop(); err != nil {
		t.Fatalf("stop investigation: %v", err)
	}
}


func TestMemoryInvestigationBoundsRetainedPageHistory(t *testing.T) {
	service := NewMemoryInvestigationService(t.TempDir())
	for i := 0; i < memoryInvestigationMaxRetainedPages+5; i++ {
		pageID := "page-" + strconv.Itoa(i)
		if err := service.RegisterPage(pageID, "main-webview", "http://localhost/", "/", "页面", "wails-main-webview"); err != nil {
			t.Fatalf("register page %s: %v", pageID, err)
		}
		if err := service.UnregisterPage(pageID); err != nil {
			t.Fatalf("unregister page %s: %v", pageID, err)
		}
	}
	pages, _ := service.GetPagesAndOperations()
	if len(pages) > memoryInvestigationMaxRetainedPages {
		t.Fatalf("retained page history exceeded its cap: %d", len(pages))
	}
}

func TestMemoryInvestigationMapsWebViewFrameToUniquePageFrame(t *testing.T) {
	service := &MemoryInvestigationService{
		pages: map[string]*MemoryInvestigationPageSnapshot{
			"page-1": {
				PageID: "page-1", WindowID: 7, Status: "active", URL: "https://example.test/",
				Frames: []MemoryInvestigationFrameSnapshot{
					{FrameID: "dom-frame-1", Name: "chat", URL: "https://example.test/chat"},
				},
			},
		},
	}
	processes := []MemoryInvestigationProcess{{
		PID: 1234,
		WindowCandidates: []MemoryInvestigationWindowCandidate{{
			WindowName: "main", WindowID: 7, WebViewInstanceID: "main:7",
		}},
		AssociatedFrames: []MemoryInvestigationFrameAssociation{{
			EnvironmentGroupID: "udf:test", WebViewFrameID: "9001", Name: "chat",
			URL: "https://example.test/chat", Kind: "iframe",
			MappingStatus: "webview_frame_confirmed",
		}},
	}}
	service.applyPageWindowAssociationsLocked(processes, nil)
	if processes[0].AssociatedPageMappingStatus != "confirmed" {
		t.Fatalf("expected page mapping confirmed, got %q", processes[0].AssociatedPageMappingStatus)
	}
	if len(processes[0].AssociatedFrames) != 1 {
		t.Fatalf("expected one associated WebView2 frame, got %d", len(processes[0].AssociatedFrames))
	}
	frame := processes[0].AssociatedFrames[0]
	if frame.MappingStatus != "confirmed" || frame.PageID != "page-1" || frame.FrameID != "dom-frame-1" {
		t.Fatalf("expected exact page/frame association, got %+v", frame)
	}
	if frame.WebViewFrameID != "9001" {
		t.Fatalf("expected WebView2 frame ID to be preserved, got %q", frame.WebViewFrameID)
	}
}

func TestMemoryInvestigationDoesNotGuessWhenPageFrameMatchIsAmbiguous(t *testing.T) {
	service := &MemoryInvestigationService{
		pages: map[string]*MemoryInvestigationPageSnapshot{
			"page-1": {
				PageID: "page-1", WindowID: 7, Status: "active", URL: "https://example.test/",
				Frames: []MemoryInvestigationFrameSnapshot{
					{FrameID: "dom-frame-1", Name: "chat", URL: "https://example.test/chat"},
					{FrameID: "dom-frame-2", Name: "chat", URL: "https://example.test/chat"},
				},
			},
		},
	}
	processes := []MemoryInvestigationProcess{{
		PID: 1234,
		WindowCandidates: []MemoryInvestigationWindowCandidate{{
			WindowName: "main", WindowID: 7, WebViewInstanceID: "main:7",
		}},
		AssociatedFrames: []MemoryInvestigationFrameAssociation{{
			EnvironmentGroupID: "udf:abc", WindowID: 7, WebViewFrameID: "9001", Name: "chat",
			URL: "https://example.test/chat", Kind: "iframe",
			MappingStatus: "webview_frame_confirmed",
		}},
	}}
	service.applyPageWindowAssociationsLocked(processes, nil)
	if got := processes[0].AssociatedFrames[0].MappingStatus; got != "ambiguous_frame_parent_or_page" {
		t.Fatalf("expected ambiguous frame mapping, got %q", got)
	}
	if processes[0].AssociatedFrames[0].PageID != "" || processes[0].AssociatedFrames[0].FrameID != "" {
		t.Fatal("ambiguous frame match must not be assigned to an arbitrary page frame")
	}
}

func TestMemoryInvestigationKeepsPageAssociationWhenNestedFrameIsNotInTopDocumentDOM(t *testing.T) {
	service := &MemoryInvestigationService{
		pages: map[string]*MemoryInvestigationPageSnapshot{
			"page-1": {
				PageID: "page-1", WindowID: 7, Status: "active", URL: "https://example.test/",
				Frames: []MemoryInvestigationFrameSnapshot{},
			},
		},
	}
	processes := []MemoryInvestigationProcess{{
		PID: 1234,
		WindowCandidates: []MemoryInvestigationWindowCandidate{{
			WindowName: "main", WindowID: 7, WebViewInstanceID: "main:7",
		}},
		AssociatedFrames: []MemoryInvestigationFrameAssociation{{
			EnvironmentGroupID: "udf:test", WebViewFrameID: "9001", URL: "https://example.test/", Kind: "main_frame",
			MappingStatus: "webview_frame_confirmed",
		}, {
			EnvironmentGroupID: "udf:test", WebViewFrameID: "9002", ParentWebViewFrameID: "9001",
			Name: "nested", URL: "https://example.test/nested", Kind: "iframe",
			MappingStatus: "webview_frame_confirmed",
		}},
	}}
	service.applyPageWindowAssociationsLocked(processes, nil)
	frame := processes[0].AssociatedFrames[1]
	if frame.PageID != "page-1" || frame.FrameID != "" {
		t.Fatalf("expected page-only association without a guessed DOM frame ID, got %+v", frame)
	}
	if frame.MappingStatus != "page_confirmed_frame_unmatched" {
		t.Fatalf("expected explicit page-only mapping status, got %q", frame.MappingStatus)
	}
}


func TestMemoryInvestigationUsesPerWindowMainFrameIDForIdenticalURLs(t *testing.T) {
	service := &MemoryInvestigationService{pages: map[string]*MemoryInvestigationPageSnapshot{
		"page-a": {PageID: "page-a", WindowID: 7, Status: "active", URL: "https://example.test/"},
		"page-b": {PageID: "page-b", WindowID: 8, Status: "active", URL: "https://example.test/"},
	}}
	environmentGroups := []MemoryInvestigationEnvironmentEvidence{{
		GroupID: "udf:shared", Status: "frame_info_available",
		Windows: []MemoryInvestigationEnvironmentWindow{
			{WindowName: "main", WindowID: 7, MainFrameID: "700"},
			{WindowName: "scene", WindowID: 8, MainFrameID: "800"},
		},
	}}
	processes := []MemoryInvestigationProcess{{PID: 2301, AssociatedFrames: []MemoryInvestigationFrameAssociation{
		{EnvironmentGroupID: "udf:shared", WebViewFrameID: "700", Kind: "main_frame", URL: "https://example.test/"},
		{EnvironmentGroupID: "udf:shared", WebViewFrameID: "800", Kind: "main_frame", URL: "https://example.test/"},
	}}}
	service.applyPageWindowAssociationsLocked(processes, environmentGroups)
	if processes[0].MappingStatus != "shared" {
		t.Fatalf("same-URL windows served by one Renderer should be marked shared after exact FrameID mapping: %+v", processes[0])
	}
	if len(processes[0].AssociatedPageIDs) != 2 || processes[0].AssociatedPageIDs[0] != "page-a" || processes[0].AssociatedPageIDs[1] != "page-b" {
		t.Fatalf("expected exact per-window main-frame mapping despite duplicate URLs, got %#v", processes[0].AssociatedPageIDs)
	}
	for _, frame := range processes[0].AssociatedFrames {
		if frame.MappingStatus != "main_frame_page_confirmed_by_frame_id" || frame.PageID == "" || frame.WindowID == 0 {
			t.Fatalf("main frame was not mapped by its exact WebView2 FrameID: %+v", frame)
		}
	}
}


func TestMemoryInvestigationDoesNotAssignSharedURLToOneOfMultipleWindows(t *testing.T) {
	service := &MemoryInvestigationService{pages: map[string]*MemoryInvestigationPageSnapshot{
		"page-a": {PageID: "page-a", WindowID: 7, Status: "active", URL: "https://example.test/"},
		"page-b": {PageID: "page-b", WindowID: 8, Status: "active", URL: "https://example.test/"},
	}}
	processes := []MemoryInvestigationProcess{{PID: 2001, AssociatedFrames: []MemoryInvestigationFrameAssociation{{
		EnvironmentGroupID: "udf:shared", WebViewFrameID: "100", Kind: "main_frame", URL: "https://example.test/",
	}}}}
	service.applyPageWindowAssociationsLocked(processes, nil)
	frame := processes[0].AssociatedFrames[0]
	if frame.PageID != "" || frame.WindowID != 0 || frame.MappingStatus != "ambiguous_main_frame_page_match" {
		t.Fatalf("same-URL windows without per-window FrameID evidence must remain ambiguous: %+v", frame)
	}
}

func TestMemoryInvestigationMarksRendererSharedAcrossDistinctPages(t *testing.T) {
	service := &MemoryInvestigationService{pages: map[string]*MemoryInvestigationPageSnapshot{
		"page-a": {PageID: "page-a", WindowID: 7, Status: "active", URL: "https://example.test/a"},
		"page-b": {PageID: "page-b", WindowID: 8, Status: "active", URL: "https://example.test/b"},
	}}
	processes := []MemoryInvestigationProcess{{PID: 2002, AssociatedFrames: []MemoryInvestigationFrameAssociation{
		{EnvironmentGroupID: "udf:shared", WebViewFrameID: "101", Kind: "main_frame", URL: "https://example.test/a"},
		{EnvironmentGroupID: "udf:shared", WebViewFrameID: "102", Kind: "main_frame", URL: "https://example.test/b"},
	}}}
	service.applyPageWindowAssociationsLocked(processes, nil)
	if processes[0].MappingStatus != "shared" || processes[0].AssociatedPageMappingStatus != "shared" {
		t.Fatalf("one renderer serving multiple pages must be marked shared: %+v", processes[0])
	}
	if len(processes[0].AssociatedPageIDs) != 2 || processes[0].AssociatedPageIDs[0] != "page-a" || processes[0].AssociatedPageIDs[1] != "page-b" {
		t.Fatalf("expected both page associations to be retained: %#v", processes[0].AssociatedPageIDs)
	}
}

func TestMemoryInvestigationFrameIDsAreScopedToUserDataFolderGroup(t *testing.T) {
	service := &MemoryInvestigationService{pages: map[string]*MemoryInvestigationPageSnapshot{
		"page-a": {PageID: "page-a", WindowID: 7, Status: "active", URL: "https://example.test/a"},
		"page-b": {PageID: "page-b", WindowID: 8, Status: "active", URL: "https://example.test/b"},
	}}
	processes := []MemoryInvestigationProcess{
		{PID: 2101, AssociatedFrames: []MemoryInvestigationFrameAssociation{{EnvironmentGroupID: "udf:a", WebViewFrameID: "1", Kind: "main_frame", URL: "https://example.test/a"}}},
		{PID: 2102, AssociatedFrames: []MemoryInvestigationFrameAssociation{{EnvironmentGroupID: "udf:b", WebViewFrameID: "1", Kind: "main_frame", URL: "https://example.test/b"}}},
	}
	service.applyPageWindowAssociationsLocked(processes, nil)
	if processes[0].AssociatedFrames[0].PageID != "page-a" || processes[1].AssociatedFrames[0].PageID != "page-b" {
		t.Fatalf("frame IDs from different user-data-folder groups were mixed: %#v", processes)
	}
}

func TestMemoryInvestigationDuplicateFrameIdentityAcrossPIDsIsAmbiguous(t *testing.T) {
	service := &MemoryInvestigationService{pages: map[string]*MemoryInvestigationPageSnapshot{
		"page-a": {PageID: "page-a", WindowID: 7, Status: "active", URL: "https://example.test/"},
	}}
	processes := []MemoryInvestigationProcess{
		{PID: 2201, AssociatedFrames: []MemoryInvestigationFrameAssociation{{EnvironmentGroupID: "udf:a", WebViewFrameID: "77", Kind: "main_frame", URL: "https://example.test/"}}},
		{PID: 2202, AssociatedFrames: []MemoryInvestigationFrameAssociation{{EnvironmentGroupID: "udf:a", WebViewFrameID: "77", Kind: "main_frame", URL: "https://example.test/"}}},
	}
	service.applyPageWindowAssociationsLocked(processes, nil)
	for _, process := range processes {
		if process.MappingStatus != "ambiguous" || process.AssociatedFrames[0].PageID != "" {
			t.Fatalf("duplicate frame identity must not be assigned to either PID: %+v", process)
		}
	}
}

func TestMemoryInvestigationJSONPreservesRawMappingEvidence(t *testing.T) {
	record := memoryInvestigationRecord{
		RecordType: "process_sample",
		EnvironmentGroups: []MemoryInvestigationEnvironmentEvidence{{
			GroupID: "udf:abc", Status: "frame_info_available",
			MappingSource: "ICoreWebView2Environment13.GetProcessExtendedInfos",
			Windows: []MemoryInvestigationEnvironmentWindow{{
				WindowName: "scene", WindowID: 8, WebViewInstanceID: "scene:8", MainFrameID: "9000",
			}},
		}},
		Processes: []MemoryInvestigationProcess{{
			PID: 1234, WebView2EnvironmentGroups: []string{"udf:abc"},
			AssociatedFrames: []MemoryInvestigationFrameAssociation{{
				EnvironmentGroupID: "udf:abc", MappingSource: "ICoreWebView2Environment13.GetProcessExtendedInfos",
				WebViewFrameID: "9001", ParentWebViewFrameID: "9000", PageID: "page-1", WindowID: 8,
				FrameID: "dom-1", Name: "chat", URL: "https://example.test/chat", Kind: "iframe", MappingStatus: "confirmed",
			}},
		}},
	}
	data, err := json.Marshal(record)
	if err != nil { t.Fatalf("marshal raw mapping record: %v", err) }
	for _, expected := range []string{`"pid":1234`, `"group_id":"udf:abc"`, `"main_frame_id":"9000"`, `"webview_frame_id":"9001"`, `"parent_webview_frame_id":"9000"`, `"page_id":"page-1"`, `"window_id":8`, `"frame_id":"dom-1"`} {
		if !strings.Contains(string(data), expected) { t.Errorf("JSON omitted raw mapping evidence %s: %s", expected, data) }
	}
}
