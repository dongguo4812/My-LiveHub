//go:build windows

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"path/filepath"
	"time"

	"github.com/gorilla/websocket"
)

type RendererMemoryTraceResult struct {
	Path       string    `json:"path"`
	EventCount int       `json:"event_count"`
	DumpGUID   string    `json:"dump_guid"`
	CapturedAt time.Time `json:"captured_at"`
}

type devToolsVersion struct {
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type devToolsMessage struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type traceDataCollected struct {
	Value []json.RawMessage `json:"value"`
}

// SetDevToolsPort enables the loopback-only Chromium DevTools endpoint in
// development builds. Production builds leave it disabled.
func (s *MonitorService) SetDevToolsPort(port int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.devToolsPort = port
	s.mu.Unlock()
	if port > 0 { s.startWebView2AttributionCollector(); s.startWebView2TaskTraceCollector() }
}

// CaptureWebView2MemoryTrace asks Chromium MemoryInfra for one detailed global
// memory dump. The resulting trace contains allocator breakdowns grouped by
// native process ID, allowing the growing Renderer PID to be identified.

type RendererDOMTargetResult struct {
	TargetID string `json:"target_id"`
	Title string `json:"title"`
	URL string `json:"url"`
	Type string `json:"type"`
	Documents int `json:"documents"`
	Nodes int `json:"nodes"`
	JSEventListeners int `json:"js_event_listeners"`
	Error string `json:"error,omitempty"`
}

type RendererDOMDiagnosticsResult struct {
	Path string `json:"path"`
	TargetCount int `json:"target_count"`
	CapturedAt time.Time `json:"captured_at"`
	Targets []RendererDOMTargetResult `json:"targets"`
}


type RendererHeapSnapshotResult struct {
	Path string `json:"path"`
	TargetID string `json:"target_id"`
	Title string `json:"title"`
	URL string `json:"url"`
	SizeBytes int64 `json:"size_bytes"`
	CapturedAt time.Time `json:"captured_at"`
}

type devToolsTarget struct {
	ID string `json:"id"`
	Type string `json:"type"`
	Title string `json:"title"`
	URL string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// CaptureWebView2DOMDiagnostics enumerates page targets and reads Chromium's
// DOM counters independently for each page. Target IDs are recorded explicitly;
// they are not assumed to map one-to-one to native Renderer PIDs.
func (s *MonitorService) CaptureWebView2DOMDiagnostics() (RendererDOMDiagnosticsResult, error) {
	if s == nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("监控服务不可用") }
	s.mu.Lock()
	port := s.devToolsPort
	if port == 0 { s.mu.Unlock(); return RendererDOMDiagnosticsResult{}, fmt.Errorf("Chromium DOM 诊断仅在开发环境启用；请使用 task dev 启动") }
	if s.devToolsCaptureActive { s.mu.Unlock(); return RendererDOMDiagnosticsResult{}, fmt.Errorf("已有一次 Chromium 诊断正在采集") }
	s.devToolsCaptureActive = true
	logDir := ""
	if len(s.logDirs) > 0 { logDir = s.logDirs[0] }
	s.mu.Unlock()
	defer func(){ s.mu.Lock(); s.devToolsCaptureActive = false; s.mu.Unlock() }()
	if logDir == "" { return RendererDOMDiagnosticsResult{}, fmt.Errorf("应用日志目录不可用") }

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 5*time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil { return RendererDOMDiagnosticsResult{}, err }
	response, err := client.Do(request)
	if err != nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("读取 Chromium 页面列表失败：%w", err) }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return RendererDOMDiagnosticsResult{}, fmt.Errorf("Chromium 页面列表返回 HTTP %d", response.StatusCode) }
	var targets []devToolsTarget
	if err := json.NewDecoder(response.Body).Decode(&targets); err != nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("解析 Chromium 页面列表失败：%w", err) }

	result := RendererDOMDiagnosticsResult{CapturedAt: time.Now(), Targets: make([]RendererDOMTargetResult, 0)}
	for _, target := range targets {
		if target.Type != "page" || target.WebSocketDebuggerURL == "" { continue }
		item := RendererDOMTargetResult{TargetID: target.ID, Title: target.Title, URL: target.URL, Type: target.Type}
		debugURL, parseErr := url.Parse(target.WebSocketDebuggerURL)
		if parseErr != nil { item.Error = parseErr.Error(); result.Targets = append(result.Targets, item); continue }
		debugURL.Host = fmt.Sprintf("127.0.0.1:%d", port)
		headers := http.Header{}
		headers.Set("Origin", "http://localhost")
		conn, _, dialErr := (&websocket.Dialer{HandshakeTimeout: 4*time.Second}).DialContext(ctx, debugURL.String(), headers)
		if dialErr != nil { item.Error = fmt.Sprintf("连接页面诊断通道失败：%v", dialErr); result.Targets = append(result.Targets, item); continue }
		conn.SetReadLimit(4 << 20)
		counterJSON, commandErr := sendDevToolsCommand(conn, 1, "Memory.getDOMCounters", map[string]any{})
		_ = conn.Close()
		if commandErr != nil { item.Error = commandErr.Error() } else {
			var counters struct { Documents int `json:"documents"`; Nodes int `json:"nodes"`; JSEventListeners int `json:"jsEventListeners"` }
			if err := json.Unmarshal(counterJSON, &counters); err != nil { item.Error = fmt.Sprintf("解析 DOM 计数失败：%v", err) } else {
				item.Documents, item.Nodes, item.JSEventListeners = counters.Documents, counters.Nodes, counters.JSEventListeners
			}
		}
		result.Targets = append(result.Targets, item)
	}
	result.TargetCount = len(result.Targets)
	if result.TargetCount == 0 { return result, fmt.Errorf("Chromium 没有发现可诊断的 page Target") }
	if err := os.MkdirAll(logDir, 0o700); err != nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("创建诊断文件目录失败：%w", err) }
	filename := "webview2-dom-" + result.CapturedAt.Format("20060102-150405") + ".json"
	result.Path = filepath.Join(logDir, filename)
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("序列化 DOM 诊断结果失败：%w", err) }
	if err := os.WriteFile(result.Path, data, 0o600); err != nil { return RendererDOMDiagnosticsResult{}, fmt.Errorf("保存 DOM 诊断结果失败：%w", err) }
	return result, nil
}


func (s *MonitorService) CaptureWebView2HeapSnapshot(targetID string) (RendererHeapSnapshotResult, error) {
	if s == nil { return RendererHeapSnapshotResult{}, fmt.Errorf("监控服务不可用") }
	if targetID == "" { return RendererHeapSnapshotResult{}, fmt.Errorf("缺少页面 Target ID") }
	s.mu.Lock()
	port := s.devToolsPort
	if port == 0 { s.mu.Unlock(); return RendererHeapSnapshotResult{}, fmt.Errorf("JS 堆快照仅在开发环境启用；请使用 task dev 启动") }
	if s.devToolsCaptureActive { s.mu.Unlock(); return RendererHeapSnapshotResult{}, fmt.Errorf("已有一次 Chromium 诊断正在采集") }
	s.devToolsCaptureActive = true
	logDir := ""
	if len(s.logDirs) > 0 { logDir = s.logDirs[0] }
	s.mu.Unlock()
	defer func(){ s.mu.Lock(); s.devToolsCaptureActive = false; s.mu.Unlock() }()
	if logDir == "" { return RendererHeapSnapshotResult{}, fmt.Errorf("应用日志目录不可用") }

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 5*time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil { return RendererHeapSnapshotResult{}, err }
	response, err := client.Do(request)
	if err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("读取 Chromium 页面列表失败：%w", err) }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return RendererHeapSnapshotResult{}, fmt.Errorf("Chromium 页面列表返回 HTTP %d", response.StatusCode) }
	var targets []devToolsTarget
	if err := json.NewDecoder(response.Body).Decode(&targets); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("解析 Chromium 页面列表失败：%w", err) }
	var selected *devToolsTarget
	for i := range targets { if targets[i].ID == targetID && targets[i].Type == "page" { selected = &targets[i]; break } }
	if selected == nil { return RendererHeapSnapshotResult{}, fmt.Errorf("页面 Target 已不存在，请重新采集 DOM 计数") }

	debugURL, err := url.Parse(selected.WebSocketDebuggerURL)
	if err != nil { return RendererHeapSnapshotResult{}, err }
	debugURL.Host = fmt.Sprintf("127.0.0.1:%d", port)
	headers := http.Header{}
	headers.Set("Origin", "http://localhost")
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 5*time.Second}).DialContext(ctx, debugURL.String(), headers)
	if err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("连接页面堆诊断通道失败：%w", err) }
	defer conn.Close()
	conn.SetReadLimit(8 << 20)
	if _, err := sendDevToolsCommand(conn, 1, "HeapProfiler.enable", map[string]any{}); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("启用 JS 堆分析器失败：%w", err) }

	if err := os.MkdirAll(logDir, 0o700); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("创建诊断文件目录失败：%w", err) }
	capturedAt := time.Now()
	path := filepath.Join(logDir, "webview2-heap-"+capturedAt.Format("20060102-150405")+".heapsnapshot")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("创建 JS 堆快照文件失败：%w", err) }
	keepFile := false
	defer func(){ _ = file.Close(); if !keepFile { _ = os.Remove(path) } }()
	if err := writeDevToolsCommand(conn, 2, "HeapProfiler.takeHeapSnapshot", map[string]any{"reportProgress": false, "captureNumericValue": true}); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("启动 JS 堆快照失败：%w", err) }
	var size int64
	deadline := time.Now().Add(170*time.Second)
	completed := false
	for !completed {
		if err := ctx.Err(); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("JS 堆快照超时或已取消：%w", err) }
		_ = conn.SetReadDeadline(deadline)
		var message devToolsMessage
		if err := conn.ReadJSON(&message); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("接收 JS 堆快照数据失败：%w", err) }
		if message.Method == "HeapProfiler.addHeapSnapshotChunk" {
			var chunk struct { Chunk string `json:"chunk"` }
			if err := json.Unmarshal(message.Params, &chunk); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("解析 JS 堆快照分块失败：%w", err) }
			n, err := file.WriteString(chunk.Chunk)
			if err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("写入 JS 堆快照失败：%w", err) }
			size += int64(n)
			if size > 512<<20 { return RendererHeapSnapshotResult{}, fmt.Errorf("JS 堆快照超过 512 MB 安全上限，已中止") }
		}
		if message.ID == 2 {
			if message.Error != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("Chromium 生成 JS 堆快照失败：%s", message.Error.Message) }
			completed = true
		}
	}
	if size == 0 { return RendererHeapSnapshotResult{}, fmt.Errorf("Chromium 未返回 JS 堆快照数据") }
	if err := file.Sync(); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("刷新 JS 堆快照文件失败：%w", err) }
	if err := file.Close(); err != nil { return RendererHeapSnapshotResult{}, fmt.Errorf("关闭 JS 堆快照文件失败：%w", err) }
	keepFile = true
	return RendererHeapSnapshotResult{Path:path, TargetID:selected.ID, Title:selected.Title, URL:selected.URL, SizeBytes:size, CapturedAt:capturedAt}, nil
}

func (s *MonitorService) CaptureWebView2MemoryTrace() (RendererMemoryTraceResult, error) {
	if s == nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("监控服务不可用")
	}
	s.mu.Lock()
	port := s.devToolsPort
	if port == 0 {
		s.mu.Unlock()
		return RendererMemoryTraceResult{}, fmt.Errorf("Chromium 内存诊断仅在开发环境启用；请使用 task dev 启动")
	}
	if s.devToolsCaptureActive {
		s.mu.Unlock()
		return RendererMemoryTraceResult{}, fmt.Errorf("已有一次内存快照正在采集")
	}
	s.devToolsCaptureActive = true
	logDir := ""
	if len(s.logDirs) > 0 {
		logDir = s.logDirs[0]
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.devToolsCaptureActive = false
		s.mu.Unlock()
	}()
	if logDir == "" {
		return RendererMemoryTraceResult{}, fmt.Errorf("应用日志目录不可用")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 4 * time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/version", port), nil)
	if err != nil {
		return RendererMemoryTraceResult{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("连接 Chromium DevTools 失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return RendererMemoryTraceResult{}, fmt.Errorf("Chromium DevTools 返回 HTTP %d", response.StatusCode)
	}
	var version devToolsVersion
	if err := json.NewDecoder(response.Body).Decode(&version); err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("读取 Chromium DevTools 信息失败：%w", err)
	}
	if version.WebSocketDebuggerURL == "" {
		return RendererMemoryTraceResult{}, fmt.Errorf("Chromium 未提供 DevTools WebSocket 地址")
	}
	debugURL, err := url.Parse(version.WebSocketDebuggerURL)
	if err != nil {
		return RendererMemoryTraceResult{}, err
	}
	debugURL.Host = fmt.Sprintf("127.0.0.1:%d", port)
	headers := http.Header{}
	headers.Set("Origin", "http://localhost")
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).DialContext(ctx, debugURL.String(), headers)
	if err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("连接 Chromium 诊断通道失败：%w", err)
	}
	defer conn.Close()
	conn.SetReadLimit(128 << 20)

	processInfo, err := sendDevToolsCommand(conn, 1, "SystemInfo.getProcessInfo", map[string]any{})
	if err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("读取 Chromium 进程清单失败：%w", err)
	}
	if _, err := sendDevToolsCommand(conn, 2, "Tracing.start", map[string]any{
		"categories":    "disabled-by-default-memory-infra",
		"transferMode":  "ReportEvents",
	}); err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("启动 Chromium 内存跟踪失败：%w", err)
	}
	events := make([]json.RawMessage, 0, 256)
	dumpResponse, err := sendDevToolsCommand(conn, 3, "Tracing.requestMemoryDump", map[string]any{
		"deterministic": false,
		"levelOfDetail": "detailed",
	}, &events)
	if err != nil {
		_, _ = sendDevToolsCommand(conn, 4, "Tracing.end", map[string]any{})
		return RendererMemoryTraceResult{}, fmt.Errorf("请求 Chromium 内存快照失败：%w", err)
	}
	var dump struct {
		DumpGUID string `json:"dumpGuid"`
		Success  bool   `json:"success"`
	}
	if err := json.Unmarshal(dumpResponse, &dump); err != nil || !dump.Success {
		_, _ = sendDevToolsCommand(conn, 4, "Tracing.end", map[string]any{})
		return RendererMemoryTraceResult{}, fmt.Errorf("Chromium 未能生成完整内存快照")
	}

	if err := writeDevToolsCommand(conn, 4, "Tracing.end", map[string]any{}); err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("结束 Chromium 内存跟踪失败：%w", err)
	}
	endAcknowledged, tracingComplete := false, false
	deadline := time.Now().Add(20 * time.Second)
	for !endAcknowledged || !tracingComplete {
		_ = conn.SetReadDeadline(deadline)
		var message devToolsMessage
		if err := conn.ReadJSON(&message); err != nil {
			return RendererMemoryTraceResult{}, fmt.Errorf("读取 Chromium 内存跟踪数据失败：%w", err)
		}
		if message.ID == 4 {
			endAcknowledged = true
			if message.Error != nil {
				return RendererMemoryTraceResult{}, fmt.Errorf("Chromium 结束跟踪失败：%s", message.Error.Message)
			}
		}
		switch message.Method {
		case "Tracing.dataCollected":
			var batch traceDataCollected
			if err := json.Unmarshal(message.Params, &batch); err == nil {
				events = append(events, batch.Value...)
			}
		case "Tracing.tracingComplete":
			tracingComplete = true
		}
		if len(events) > 500000 {
			return RendererMemoryTraceResult{}, fmt.Errorf("内存跟踪事件数量异常，已停止保存")
		}
	}
	if len(events) == 0 {
		return RendererMemoryTraceResult{}, fmt.Errorf("Chromium 没有返回 MemoryInfra 数据；当前 WebView2 Runtime 可能不支持该诊断类别")
	}

	capturedAt := time.Now()
	trace := struct {
		TraceEvents []json.RawMessage `json:"traceEvents"`
		Metadata    map[string]any    `json:"metadata"`
	}{
		TraceEvents: events,
		Metadata: map[string]any{
			"capturedAt": capturedAt.Format(time.RFC3339Nano),
			"dumpGuid":   dump.DumpGUID,
			"browser":    version,
			"processInfo": json.RawMessage(processInfo),
			"purpose":    "My-LiveHub WebView2 Renderer MemoryInfra snapshot",
		},
	}
	data, err := json.Marshal(trace)
	if err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("序列化内存跟踪数据失败：%w", err)
	}
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("创建诊断文件目录失败：%w", err)
	}
	filename := "webview2-memory-" + capturedAt.Format("20060102-150405") + ".json"
	path := filepath.Join(logDir, filename)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return RendererMemoryTraceResult{}, fmt.Errorf("保存内存快照失败：%w", err)
	}
	return RendererMemoryTraceResult{
		Path: path, EventCount: len(events), DumpGUID: dump.DumpGUID, CapturedAt: capturedAt,
	}, nil
}

func writeDevToolsCommand(conn *websocket.Conn, id int, method string, params any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
}

func sendDevToolsCommand(conn *websocket.Conn, id int, method string, params any, collected ...*[]json.RawMessage) (json.RawMessage, error) {
	if err := writeDevToolsCommand(conn, id, method, params); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		_ = conn.SetReadDeadline(deadline)
		var message devToolsMessage
		if err := conn.ReadJSON(&message); err != nil {
			return nil, err
		}
		if message.Method == "Tracing.dataCollected" && len(collected) > 0 && collected[0] != nil {
			var batch traceDataCollected
			if json.Unmarshal(message.Params, &batch) == nil {
				*collected[0] = append(*collected[0], batch.Value...)
			}
		}
		if message.ID != id {
			continue
		}
		if message.Error != nil {
			return nil, fmt.Errorf("CDP %s: %s", method, message.Error.Message)
		}
		return message.Result, nil
	}
}


func (s *MonitorService) startWebView2AttributionCollector() {
 s.mu.Lock();if s.webView2AttributionStarted{s.mu.Unlock();return};s.webView2AttributionStarted=true;s.mu.Unlock()
 go func(){s.refreshWebView2PageAttributions();ticker:=time.NewTicker(10*time.Second);defer ticker.Stop();for range ticker.C{s.refreshWebView2PageAttributions()}}()
}
func (s *MonitorService) acquireWebView2Capture(port int, wait time.Duration) bool {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		if s.devToolsPort != port || port <= 0 {
			s.mu.Unlock()
			return false
		}
		if !s.devToolsCaptureActive {
			s.devToolsCaptureActive = true
			s.mu.Unlock()
			return true
		}
		s.mu.Unlock()
		select {
		case <-ticker.C:
		case <-deadline.C:
			return false
		}
	}
}

func (s *MonitorService) releaseWebView2Capture() {
	s.mu.Lock()
	s.devToolsCaptureActive = false
	s.mu.Unlock()
}

func (s *MonitorService) refreshWebView2PageAttributions() {
	s.mu.Lock()
	port := s.devToolsPort
	s.mu.Unlock()
	if port <= 0 || !s.acquireWebView2Capture(port, 20*time.Second) { return }
	defer s.releaseWebView2Capture()
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil { return }
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req)
	if err != nil { return }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return }
	var targets []devToolsTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil { return }
	framePID, mappingDiagnostics := s.webView2TraceFrameProcesses(ctx, port)
	processTypes := s.webView2TraceProcessTypes(ctx, port)
	captured := time.Now()
	items := make([]WebView2PageAttribution, 0, len(targets))
	for _, target := range targets {
		if target.Type != "page" || target.WebSocketDebuggerURL == "" { continue }
		item := WebView2PageAttribution{CapturedAt: captured, TargetID: target.ID, Title: target.Title, URL: target.URL, WindowName: classifyWebView2Window(target.Title, target.URL), MappingStatus: "unmapped", MappingDiagnostics: mappingDiagnostics}
		debugURL, parseErr := url.Parse(target.WebSocketDebuggerURL)
		if parseErr != nil { item.Error = parseErr.Error(); items = append(items, item); continue }
		debugURL.Host = fmt.Sprintf("127.0.0.1:%d", port)
		headers := http.Header{}; headers.Set("Origin", "http://localhost")
		conn, _, dialErr := (&websocket.Dialer{HandshakeTimeout: 3 * time.Second}).DialContext(ctx, debugURL.String(), headers)
		if dialErr != nil { item.Error = dialErr.Error(); items = append(items, item); continue }
		conn.SetReadLimit(2 << 20)
		raw, cmdErr := sendDevToolsCommand(conn, 1, "Page.getFrameTree", map[string]any{})
		if cmdErr == nil {
			var tree map[string]any
			if json.Unmarshal(raw, &tree) == nil {
				ft, _ := tree["frameTree"].(map[string]any); fr, _ := ft["frame"].(map[string]any)
				item.FrameID, _ = fr["id"].(string)
				if frameURL, ok := fr["url"].(string); ok && frameURL != "" { item.URL = frameURL }
				if pid, ok := framePID[item.FrameID]; ok { item.RendererPID, item.MappingStatus, item.ProcessType = pid, "exact-frame", processTypes[pid] }
			} else { item.Error = "Page.getFrameTree returned invalid JSON structure" }
		} else { item.Error = cmdErr.Error() }
		_ = conn.Close()
		items = append(items, item)
	}
	s.mu.Lock(); if s.devToolsPort == port { s.webView2PageAttributions = items }; s.mu.Unlock()
}
func intNumber(v any) int {
	switch n := v.(type) {
	case float64: return int(n)
	case int: return n
	case int64: return int(n)
	case uint64: return int(n)
	case json.Number: parsed, _ := n.Int64(); return int(parsed)
	case string: parsed, _ := strconv.Atoi(n); return parsed
	default: return 0
	}
}
func classifyWebView2Window(title,rawURL string)string{
 u,_:=url.Parse(rawURL);hash:=strings.ToLower(u.Fragment);lower:=strings.ToLower(rawURL)
 switch{case strings.Contains(hash,"/danmaku/overlay"):return "danmaku-overlay";case strings.Contains(hash,"/music/lyrics-overlay"):return "music-lyrics-overlay";case strings.Contains(hash,"/scene/"):return "scene-window";case strings.Contains(u.Hostname(),"bilibili.com"):return "bilibili-webview-player";case strings.Contains(hash,"/simulator/"):return "simulator";case u.Hostname()=="localhost"||u.Hostname()=="127.0.0.1"||u.Hostname()=="wails.localhost"||strings.HasPrefix(lower,"file:"):return "main-window";default:return "unknown"}
}
func(s *MonitorService)webView2TraceProcessTypes(ctx context.Context,port int)map[uint32]string{
 out:=make(map[uint32]string);_,conn,err:=s.openWebView2BrowserCDP(ctx,port);if err!=nil{return out};defer conn.Close();raw,err:=sendDevToolsCommand(conn,1,"SystemInfo.getProcessInfo",map[string]any{});if err!=nil{return out}
 var root map[string]any;if json.Unmarshal(raw,&root)==nil{if list,ok:=root["processInfo"].([]any);ok{for _,entry:=range list{p,_:=entry.(map[string]any);id:=uint32(intNumber(p["id"]));typ,_:=p["type"].(string);if id>0{out[id]=typ}}}};return out
}
// webView2TraceFrameProcesses obtains Chromium's authoritative frame -> renderer
// process mapping. TracingStartedInBrowser is emitted asynchronously after
// Tracing.start; ending the trace immediately can produce a valid empty trace
// and silently leave every WebView window unmapped.
func (s *MonitorService) webView2TraceFrameProcesses(ctx context.Context, port int) (map[string]uint32, WebView2FrameMappingDiagnostics) {
	out := make(map[string]uint32)
	diag := WebView2FrameMappingDiagnostics{CapturedAt: time.Now(), Categories: "toplevel,metadata,devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.frame", Stage: "browser_cdp_connect"}
	_, conn, err := s.openWebView2BrowserCDP(ctx, port)
	if err != nil { diag.Error = err.Error(); return out, diag }
	defer conn.Close()
	var events []json.RawMessage
	diag.Stage = "tracing_start"
	if _, err := sendDevToolsCommand(conn, 1, "Tracing.start", map[string]any{"categories": diag.Categories, "transferMode": "ReportEvents"}, &events); err != nil {
		diag.Error = err.Error(); return out, diag
	}
	diag.Started = true
	diag.Stage = "metadata_wait"
	select {
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
		diag.Error = "context cancelled while waiting for tracing metadata: " + ctx.Err().Error()
		_ = conn.Close(); return out, diag
	}
	diag.Stage = "tracing_end"
	if err := writeDevToolsCommand(conn, 2, "Tracing.end", map[string]any{}); err != nil { diag.Error = err.Error(); return out, diag }
	acknowledged, complete := false, false
	deadline := time.Now().Add(8 * time.Second)
	for !acknowledged || !complete {
		if ctx.Err() != nil { diag.Error = "context cancelled while collecting trace: " + ctx.Err().Error(); break }
		_ = conn.SetReadDeadline(deadline)
		var msg devToolsMessage
		if err := conn.ReadJSON(&msg); err != nil { diag.Error = "waiting for tracing completion: " + err.Error(); break }
		if msg.ID == 2 { acknowledged = true; if msg.Error != nil { diag.Error = "Tracing.end: " + msg.Error.Message; break } }
		if msg.Method == "Tracing.dataCollected" {
			var batch traceDataCollected
			if json.Unmarshal(msg.Params, &batch) == nil { events = append(events, batch.Value...) }
		}
		if msg.Method == "Tracing.tracingComplete" { complete = true }
	}
	diag.EndAcknowledged, diag.TraceComplete, diag.EventCount = acknowledged, complete, len(events)
	diag.Stage = "parse_trace_events"
	out = parseWebView2FrameProcessEvents(events, &diag)
	diag.MappedFrameCount = len(out)
	frameMappingEventCount := diag.MetadataEventCount + diag.ProcessReadyEventCount + diag.FrameCommittedEventCount + diag.TimelineFrameEventCount
	if frameMappingEventCount == 0 && diag.Error == "" {
		diag.Error = "Trace completed without usable frame-to-process evidence (browser metadata or devtools.timeline frame events); inspect event_names and enabled_categories"
	} else if frameMappingEventCount > 0 && diag.MappedFrameCount == 0 && diag.Error == "" {
		diag.Error = "Frame mapping events received but contained no valid frame/processId pairs; inspect raw_mapping_events"
	}
	return out, diag
}


// parseWebView2FrameProcessEvents accepts Chromium's three frame-to-process
// mapping events. Keeping this parser pure makes the protocol contract testable
// without a running WebView2 instance.
func parseWebView2FrameProcessEvents(events []json.RawMessage, diag *WebView2FrameMappingDiagnostics) map[string]uint32 {
	out := make(map[string]uint32)
	for _, raw := range events {
		var event map[string]any
		if json.Unmarshal(raw, &event) != nil {
			if diag != nil { diag.MalformedEventCount++ }
			continue
		}
		name, _ := event["name"].(string)
		if diag != nil && name != "" { diag.EventNames = appendUniqueString(diag.EventNames, name) }
		args, _ := event["args"].(map[string]any)
		data, _ := args["data"].(map[string]any)
		// Chromium devtools.timeline events (for example Paint) carry the
		// originating frame in args.data.frame and the renderer PID in event.pid.
		// This is an independent, directly observed mapping source when browser
		// metadata events are absent from a WebView2 trace.
		if data != nil {
			category, _ := event["cat"].(string)
			frameID, _ := data["frame"].(string)
			pid := uint32(intNumber(event["pid"]))
			if frameID != "" && pid > 0 && strings.Contains(category, "devtools.timeline") {
				out[frameID] = pid
				if diag != nil { diag.TimelineFrameEventCount++ }
			}
		}
		if data == nil { continue }
		var frameEntries []any
		switch name {
		case "TracingStartedInBrowser":
			if diag != nil {
				diag.MetadataEventCount++
				if len(diag.MetadataEvents) < 10 { diag.MetadataEvents = append(diag.MetadataEvents, string(raw)) }
			}
			frameEntries, _ = data["frames"].([]any)
		case "ProcessReadyInBrowser":
			if diag != nil { diag.ProcessReadyEventCount++ }
			frameEntries = []any{data}
		case "FrameCommittedInBrowser":
			if diag != nil { diag.FrameCommittedEventCount++ }
			frameEntries = []any{data}
		default:
			continue
		}
		if diag != nil && len(diag.RawMappingEvents) < 30 { diag.RawMappingEvents = append(diag.RawMappingEvents, string(raw)) }
		for _, entry := range frameEntries {
			frame, _ := entry.(map[string]any)
			frameID, _ := frame["frame"].(string)
			if frameID == "" { frameID, _ = frame["frameId"].(string) }
			if frameID == "" { frameID, _ = frame["frame_id"].(string) }
			if nested, ok := frame["frame"].(map[string]any); ok && frameID == "" { frameID, _ = nested["id"].(string) }
			pid := uint32(intNumber(frame["processId"]))
			if pid == 0 { pid = uint32(intNumber(frame["process_id"])) }
			if pid == 0 { pid = uint32(intNumber(frame["rendererProcessId"])) }
			if process, ok := frame["process"].(map[string]any); ok && pid == 0 { pid = uint32(intNumber(process["id"])) }
			if frameID != "" && pid > 0 { out[frameID] = pid }
		}
	}
	if diag != nil { diag.MappedFrameCount = len(out) }
	return out
}

func appendUniqueString(values []string, value string) []string {
	for _, existing := range values { if existing == value { return values } }
	return append(values, value)
}
func(s *MonitorService)openWebView2BrowserCDP(ctx context.Context,port int)(devToolsVersion,*websocket.Conn,error){
 var v devToolsVersion;req,err:=http.NewRequestWithContext(ctx,http.MethodGet,fmt.Sprintf("http://127.0.0.1:%d/json/version",port),nil);if err!=nil{return v,nil,err}
 resp,err:=(&http.Client{Timeout:3*time.Second}).Do(req);if err!=nil{return v,nil,err};defer resp.Body.Close();if resp.StatusCode!=http.StatusOK{return v,nil,fmt.Errorf("DevTools HTTP %d",resp.StatusCode)}
 if err=json.NewDecoder(resp.Body).Decode(&v);err!=nil{return v,nil,err};u,err:=url.Parse(v.WebSocketDebuggerURL);if err!=nil{return v,nil,err};u.Host=fmt.Sprintf("127.0.0.1:%d",port)
 h:=http.Header{};h.Set("Origin","http://localhost");conn,_,err:=(&websocket.Dialer{HandshakeTimeout:3*time.Second}).DialContext(ctx,u.String(),h);if err!=nil{return v,nil,err};conn.SetReadLimit(16<<20);return v,conn,nil
}
