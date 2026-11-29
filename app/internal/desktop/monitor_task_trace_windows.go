//go:build windows

package desktop

import (
 "context"
 "encoding/json"
 "fmt"
 "net/http"
 "net/url"
 "sort"
 "time"
 "github.com/gorilla/websocket"
)

type WebView2TaskFrame struct {
 FunctionName string `json:"function_name"`
 URL string `json:"url"`
 LineNumber int `json:"line_number"`
 ColumnNumber int `json:"column_number"`
 SelfTimeMS float64 `json:"self_time_ms"`
 Samples int `json:"samples"`
}
type WebView2AllocationSite struct {
 FunctionName string `json:"function_name"`
 URL string `json:"url"`
 LineNumber int `json:"line_number"`
 ColumnNumber int `json:"column_number"`
 AllocatedBytes uint64 `json:"allocated_bytes"`
}
type WebView2TaskTrace struct {
 CapturedAt time.Time `json:"captured_at"`
 TargetID string `json:"target_id"`
 Title string `json:"title"`
 URL string `json:"url"`
 WindowName string `json:"window_name"`
 RendererPID uint32 `json:"renderer_pid"`
 ProcessType string `json:"process_type"`
 MappingStatus string `json:"mapping_status"`
 CPUProfileActive bool `json:"cpu_profile_active"`
 CPUProfileDurationMS float64 `json:"cpu_profile_duration_ms"`
 TaskFrames []WebView2TaskFrame `json:"task_frames"`
 AllocationSamplingActive bool `json:"allocation_sampling_active"`
 AllocationSampleCount int `json:"allocation_sample_count"`
 AllocationTotalBytes uint64 `json:"allocation_total_bytes"`
 AllocationSites []WebView2AllocationSite `json:"allocation_sites"`
 Error string `json:"error,omitempty"`
}

func (s *MonitorService) startWebView2TaskTraceCollector() {
 s.mu.Lock()
 if s.webView2TaskTraceStarted || s.devToolsPort<=0 { s.mu.Unlock(); return }
 s.webView2TaskTraceStarted=true
 s.mu.Unlock()
 go func(){ ticker:=time.NewTicker(20*time.Second); defer ticker.Stop(); for { s.collectWebView2TaskTraces(); <-ticker.C } }()
}
func (s *MonitorService) collectWebView2TaskTraces() {
 s.mu.Lock()
 port:=s.devToolsPort
 if port<=0 || s.devToolsCaptureActive { s.mu.Unlock(); return }
 s.devToolsCaptureActive=true
 attrs:=append([]WebView2PageAttribution(nil),s.webView2PageAttributions...)
 s.mu.Unlock()
 defer func(){s.mu.Lock();s.devToolsCaptureActive=false;s.mu.Unlock()}()
 ctx,cancel:=context.WithTimeout(context.Background(),18*time.Second);defer cancel()
 req,err:=http.NewRequestWithContext(ctx,http.MethodGet,fmt.Sprintf("http://127.0.0.1:%d/json/list",port),nil);if err!=nil{return}
 resp,err:=(&http.Client{Timeout:4*time.Second}).Do(req);if err!=nil{return};defer resp.Body.Close();if resp.StatusCode!=http.StatusOK{return}
 var targets []devToolsTarget;if json.NewDecoder(resp.Body).Decode(&targets)!=nil{return}
 byTarget:=make(map[string]WebView2PageAttribution,len(attrs));for _,a:=range attrs{byTarget[a.TargetID]=a}
 results:=make([]WebView2TaskTrace,0,len(targets))
 for _,target:=range targets {
  if target.Type!="page"||target.WebSocketDebuggerURL==""{continue}
  tr:=WebView2TaskTrace{CapturedAt:time.Now(),TargetID:target.ID,Title:target.Title,URL:target.URL,WindowName:classifyWebView2Window(target.Title,target.URL),MappingStatus:"unmapped",TaskFrames:[]WebView2TaskFrame{},AllocationSites:[]WebView2AllocationSite{}}
  if a,ok:=byTarget[target.ID];ok{tr.WindowName=a.WindowName;tr.RendererPID=a.RendererPID;tr.ProcessType=a.ProcessType;tr.MappingStatus=a.MappingStatus}
  u,e:=url.Parse(target.WebSocketDebuggerURL);if e!=nil{tr.Error=e.Error();results=append(results,tr);continue}
  u.Host=fmt.Sprintf("127.0.0.1:%d",port);h:=http.Header{};h.Set("Origin","http://localhost")
  conn,_,e:=(&websocket.Dialer{HandshakeTimeout:3*time.Second}).DialContext(ctx,u.String(),h);if e!=nil{tr.Error=e.Error();results=append(results,tr);continue}
  conn.SetReadLimit(24<<20)
    s.mu.Lock();cpuRunning:=s.webView2CPUProfilers[target.ID];heapRunning:=s.webView2HeapProfilers[target.ID];if s.webView2CPUProfilers==nil{s.webView2CPUProfilers=make(map[string]bool)};if s.webView2HeapProfilers==nil{s.webView2HeapProfilers=make(map[string]bool)};s.mu.Unlock()
  if !cpuRunning { _,e=sendDevToolsCommand(conn,1,"Profiler.enable",map[string]any{});if e==nil{_,e=sendDevToolsCommand(conn,2,"Profiler.start",map[string]any{});if e==nil{s.mu.Lock();s.webView2CPUProfilers[target.ID]=true;s.mu.Unlock()}};if e!=nil&&tr.Error==""{tr.Error="CPU 采样启动失败: "+e.Error()} } else { profile,e:=sendDevToolsCommand(conn,1,"Profiler.stop",map[string]any{});if e==nil{parseWebView2CPUProfile(profile,&tr);tr.CPUProfileActive=true;_,e=sendDevToolsCommand(conn,2,"Profiler.start",map[string]any{})};if e!=nil{tr.CPUProfileActive=false;s.mu.Lock();delete(s.webView2CPUProfilers,target.ID);s.mu.Unlock();if tr.Error==""{tr.Error="CPU 调用栈采集/重启失败: "+e.Error()}}}
  if !heapRunning { _,e=sendDevToolsCommand(conn,3,"HeapProfiler.enable",map[string]any{});if e==nil{_,e=sendDevToolsCommand(conn,4,"HeapProfiler.startSampling",map[string]any{"samplingInterval":32768});if e==nil{s.mu.Lock();s.webView2HeapProfilers[target.ID]=true;s.mu.Unlock()}};if e!=nil&&tr.Error==""{tr.Error="分配采样启动失败: "+e.Error()} } else { profile,e:=sendDevToolsCommand(conn,3,"HeapProfiler.stopSampling",map[string]any{});if e==nil{parseWebView2AllocationProfile(profile,&tr);tr.AllocationSamplingActive=true;_,e=sendDevToolsCommand(conn,4,"HeapProfiler.startSampling",map[string]any{"samplingInterval":32768})};if e!=nil{tr.AllocationSamplingActive=false;s.mu.Lock();delete(s.webView2HeapProfilers,target.ID);s.mu.Unlock();if tr.Error==""{tr.Error="分配调用栈采集/重启失败: "+e.Error()}}}
  _=conn.Close()
  sort.Slice(tr.TaskFrames,func(i,j int)bool{return tr.TaskFrames[i].SelfTimeMS>tr.TaskFrames[j].SelfTimeMS});if len(tr.TaskFrames)>40{tr.TaskFrames=tr.TaskFrames[:40]}
  sort.Slice(tr.AllocationSites,func(i,j int)bool{return tr.AllocationSites[i].AllocatedBytes>tr.AllocationSites[j].AllocatedBytes});if len(tr.AllocationSites)>40{tr.AllocationSites=tr.AllocationSites[:40]}
  results=append(results,tr)
 }
 s.mu.Lock();if s.devToolsPort==port{s.webView2TaskTraces=results};s.mu.Unlock()
}
func parseWebView2CPUProfile(raw json.RawMessage,tr *WebView2TaskTrace){
 var root map[string]any;if json.Unmarshal(raw,&root)!=nil{return};prof,_:=root["profile"].(map[string]any);if prof==nil{prof=root}
 nodes,_:=prof["nodes"].([]any);samples,_:=prof["samples"].([]any);deltas,_:=prof["timeDeltas"].([]any)
 start,_:=prof["startTime"].(float64);end,_:=prof["endTime"].(float64);if end>start{tr.CPUProfileDurationMS=(end-start)/1000}
 type timing struct{count int;micros float64};byNode:=make(map[int]timing)
 for i,v:=range samples{n,ok:=v.(float64);if !ok{continue};t:=byNode[int(n)];t.count++;if i<len(deltas){if d,ok:=deltas[i].(float64);ok{t.micros+=d}};byNode[int(n)]=t}
 for _,v:=range nodes{node,ok:=v.(map[string]any);if !ok{continue};id:=intNumber(node["id"]);cf,_:=node["callFrame"].(map[string]any);if cf==nil{continue};t:=byNode[id];if t.count==0{continue}
 fn,_:=cf["functionName"].(string);source,_:=cf["url"].(string)
 tr.TaskFrames=append(tr.TaskFrames,WebView2TaskFrame{FunctionName:fn,URL:source,LineNumber:intNumber(cf["lineNumber"]),ColumnNumber:intNumber(cf["columnNumber"]),SelfTimeMS:t.micros/1000,Samples:t.count})
 }
}
func parseWebView2AllocationProfile(raw json.RawMessage,tr *WebView2TaskTrace){
 var root map[string]any;if json.Unmarshal(raw,&root)!=nil{return};prof,_:=root["profile"].(map[string]any);if prof==nil{prof=root}
 samples,_:=prof["samples"].([]any);tr.AllocationSampleCount=len(samples);if head,ok:=prof["head"].(map[string]any);ok{walkWebView2AllocationNode(head,tr)}
}
func walkWebView2AllocationNode(node map[string]any,tr *WebView2TaskTrace){
 cf,_:=node["callFrame"].(map[string]any);size:=uint64(intNumber(node["selfSize"]))
 if size>0&&cf!=nil{fn,_:=cf["functionName"].(string);source,_:=cf["url"].(string);tr.AllocationTotalBytes+=size;tr.AllocationSites=append(tr.AllocationSites,WebView2AllocationSite{FunctionName:fn,URL:source,LineNumber:intNumber(cf["lineNumber"]),ColumnNumber:intNumber(cf["columnNumber"]),AllocatedBytes:size})}
 children,_:=node["children"].([]any);for _,v:=range children{if child,ok:=v.(map[string]any);ok{walkWebView2AllocationNode(child,tr)}}
}
