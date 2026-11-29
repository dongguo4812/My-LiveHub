//go:build windows

package desktop

import (
 "context"
 "encoding/json"
 "fmt"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
  "runtime/pprof"
 "sort"
 "strings"
 "time"
 "github.com/gorilla/websocket"
)

const webView2TaskInstrumentation = `Boolean(window.__mhlTaskTrace && window.__mhlTaskTrace.version === 5)`;
func (s *MonitorService) startWebView2TaskTraceCollector() {
 s.mu.Lock()
 if s.webView2TaskTraceStarted || s.devToolsPort<=0 { s.mu.Unlock(); return }
 s.webView2TaskTraceStarted=true
 s.mu.Unlock()
 go func(){
  time.Sleep(5*time.Second)
  ticker:=time.NewTicker(5*time.Second)
  defer ticker.Stop()
  for { s.collectWebView2AutomaticTasks(); <-ticker.C }
 }()
}
func (s *MonitorService) collectWebView2TaskTraces() {
 s.mu.Lock()
 port:=s.devToolsPort
 s.mu.Unlock()
 if port<=0 || !s.acquireWebView2Capture(port,20*time.Second) { return }
 s.mu.Lock()
 attrs:=append([]WebView2PageAttribution(nil),s.webView2PageAttributions...)
 s.mu.Unlock()
 defer func(){
  // Refresh PID mappings after the profiler releases the shared DevTools gate.
  s.releaseWebView2Capture()
  s.refreshWebView2PageAttributions()
 }()
 ctx,cancel:=context.WithTimeout(context.Background(),55*time.Second)
 defer cancel()
 req,err:=http.NewRequestWithContext(ctx,http.MethodGet,fmt.Sprintf("http://127.0.0.1:%d/json/list",port),nil)
 if err!=nil{return}
 resp,err:=(&http.Client{Timeout:4*time.Second}).Do(req)
 if err!=nil{return}
 defer resp.Body.Close()
 if resp.StatusCode!=http.StatusOK{return}
 var targets []devToolsTarget
 if json.NewDecoder(resp.Body).Decode(&targets)!=nil{return}
 byTarget:=make(map[string]WebView2PageAttribution,len(attrs))
 for _,a:=range attrs{byTarget[a.TargetID]=a}
 results:=make([]WebView2TaskTrace,0,len(targets))
 heapTriggers:=make([]webView2HeapSnapshotTrigger,0)
 for _,target:=range targets {
  if target.Type!="page"||target.WebSocketDebuggerURL==""{continue}
  attribution,hasAttribution:=byTarget[target.ID]
  windowName:=classifyWebView2Window(target.Title,target.URL)
  if hasAttribution&&attribution.WindowName!=""{windowName=attribution.WindowName}
  // Collect every known application WebView2 window. Exclude only the
  // diagnostic dashboard itself and targets that cannot be attributed to an
  // application window; otherwise leaks in scene/overlay/player windows vanish.
  if windowName=="unknown"||strings.Contains(target.URL,"#/memory-trace"){continue}
  tr:=WebView2TaskTrace{CapturedAt:time.Now(),TargetID:target.ID,Title:target.Title,URL:target.URL,WindowName:windowName,MappingStatus:"unmapped",TaskFrames:[]WebView2TaskFrame{},AllocationSites:[]WebView2AllocationSite{},AutomaticTasks:[]WebView2AutomaticTask{},ComponentLifetimes:[]WebView2ComponentLifetime{}}
  if hasAttribution{tr.RendererPID=attribution.RendererPID;tr.ProcessType=attribution.ProcessType;tr.MappingStatus=attribution.MappingStatus}
  u,e:=url.Parse(target.WebSocketDebuggerURL)
  if e!=nil{tr.Error=e.Error();results=append(results,tr);continue}
  u.Host=fmt.Sprintf("127.0.0.1:%d",port)
  h:=http.Header{}
  h.Set("Origin","http://localhost")
  conn,_,e:=(&websocket.Dialer{HandshakeTimeout:3*time.Second}).DialContext(ctx,u.String(),h)
  if e!=nil{tr.Error=e.Error();results=append(results,tr);continue}
  conn.SetReadLimit(24<<20)
  commandID:=0
  command:=func(method string,params map[string]any)(json.RawMessage,error){commandID++;return sendDevToolsCommand(conn,commandID,method,params)}
  addError:=func(label string,e error){if e==nil{return};if tr.Error!=""{tr.Error+="; "};tr.Error+=label+": "+e.Error()}
  _,cpuEnableErr:=command("Profiler.enable",map[string]any{})
  addError("CPU Profiler 启用失败",cpuEnableErr)
  _,heapEnableErr:=command("HeapProfiler.enable",map[string]any{})
  addError("HeapProfiler 启用失败",heapEnableErr)
  heapUsageRaw,heapUsageErr:=command("Runtime.getHeapUsage",map[string]any{})
  heapTriggerReason:=""
  if heapUsageErr==nil {
   var usage struct { UsedSize uint64 `json:"usedSize"` }
   if json.Unmarshal(heapUsageRaw,&usage)==nil && usage.UsedSize>0 {
    tr.JSHeapUsedBytes=usage.UsedSize
    if s.observeWebView2HeapGrowth(target.ID,usage.UsedSize) { heapTriggerReason="JS Heap 持续增长 >= 32 MiB" }
   }
  } else { addError("JS Heap 用量读取失败",heapUsageErr) }
  domRaw,domErr:=command("Memory.getDOMCounters",map[string]any{})
  if domErr==nil {
   var counters struct { Documents int `json:"documents"`; Nodes int `json:"nodes"`; JSEventListeners int `json:"jsEventListeners"` }
   if json.Unmarshal(domRaw,&counters)==nil {
    tr.DOMDocuments=counters.Documents;tr.DOMNodes=counters.Nodes;tr.DOMEventListeners=counters.JSEventListeners
    if s.observeWebView2DOMGrowth(target.ID,uint64(max(0,counters.Nodes)),uint64(max(0,counters.JSEventListeners))) {
     if heapTriggerReason=="" { heapTriggerReason="DOM 节点增长 >= 500 或事件监听器增长 >= 300" } else { heapTriggerReason+="；同时 DOM 计数增长" }
    }
   } else { addError("DOM 计数解析失败",fmt.Errorf("CDP 返回值不是有效 JSON")) }
  } else { addError("DOM 计数读取失败",domErr) }
  if heapTriggerReason!="" { tr.HeapSnapshotTriggered=true;heapTriggers=append(heapTriggers,webView2HeapSnapshotTrigger{TargetID:target.ID,Title:target.Title,URL:target.URL,WindowName:tr.WindowName,UsedBytes:tr.JSHeapUsedBytes,Reason:heapTriggerReason,TriggeredAt:time.Now()}) }
  instrumentResult,instrumentErr:=command("Runtime.evaluate",map[string]any{"expression":webView2TaskInstrumentation,"returnByValue":true})
  addError("启动埋点状态读取失败",instrumentErr)
  if instrumentErr==nil { var status struct { Result struct { Value bool `json:"value"` } `json:"result"` };if json.Unmarshal(instrumentResult,&status)==nil&&!status.Result.Value{addError("页面启动埋点未就绪",fmt.Errorf("未检测到启动早期安装的任务追踪器"))} }
  cpuStarted,heapStarted:=false,false
  if cpuEnableErr==nil{_,e=command("Profiler.start",map[string]any{});if e==nil{cpuStarted=true}else{addError("CPU Profiler 启动失败",e)}}
  if heapEnableErr==nil{_,e=command("HeapProfiler.startSampling",map[string]any{"samplingInterval":32768});if e==nil{heapStarted=true}else{addError("HeapProfiler 启动失败",e)}}
  if cpuStarted||heapStarted{time.Sleep(3*time.Second)}
  if cpuStarted{profile,e:=command("Profiler.stop",map[string]any{});if e==nil{parseWebView2CPUProfile(profile,&tr);tr.CPUProfileCaptured=true}else{addError("CPU Profile 读取失败",e)}}
  if heapStarted{profile,e:=command("HeapProfiler.stopSampling",map[string]any{});if e==nil{parseWebView2AllocationProfile(profile,&tr);tr.AllocationSamplingCaptured=true}else{addError("Allocation Profile 读取失败",e)}}
  taskExpression:=`({tasks:Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.tasks)||[]).map(([,t])=>({kind:t.kind,name:t.name,count:t.count,total_duration_ms:t.total_duration_ms,max_duration_ms:t.max_duration_ms,last_at:t.last_at,schedule_stack:t.schedule_stack,created_count:t.created_count||0,cleared_count:t.cleared_count||0,active_count:t.active_count||0})),components:Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.components)||[]).map(([,c])=>c)})`
  taskRaw,taskErr:=command("Runtime.evaluate",map[string]any{"expression":taskExpression,"returnByValue":true})
  if taskErr==nil{
   var root map[string]any
   if json.Unmarshal(taskRaw,&root)==nil{
    remote,_:=root["result"].(map[string]any)
    if exception,ok:=remote["exceptionDetails"];ok&&exception!=nil{addError("自动任务快照执行失败",fmt.Errorf("%v",exception))}else{
     snapshot,_:=remote["value"].(map[string]any)
     values,_:=snapshot["tasks"].([]any)
     for _,v:=range values{b,_:=json.Marshal(v);var task WebView2AutomaticTask;if json.Unmarshal(b,&task)==nil{tr.AutomaticTasks=append(tr.AutomaticTasks,task)}}
     componentValues,_:=snapshot["components"].([]any)
     for _,v:=range componentValues{b,_:=json.Marshal(v);var component WebView2ComponentLifetime;if json.Unmarshal(b,&component)==nil{tr.ComponentLifetimes=append(tr.ComponentLifetimes,component)}}
    }
   }else{addError("自动任务快照解析失败",fmt.Errorf("CDP 返回值不是有效 JSON"))}
  }else{addError("自动任务快照读取失败",taskErr)}
  _=conn.Close()
  sort.Slice(tr.TaskFrames,func(i,j int)bool{return tr.TaskFrames[i].SelfTimeMS>tr.TaskFrames[j].SelfTimeMS})
  if len(tr.TaskFrames)>40{tr.TaskFrames=tr.TaskFrames[:40]}
  sort.Slice(tr.AllocationSites,func(i,j int)bool{return tr.AllocationSites[i].AllocatedBytes>tr.AllocationSites[j].AllocatedBytes})
  if len(tr.AllocationSites)>40{tr.AllocationSites=tr.AllocationSites[:40]}
  sort.Slice(tr.AutomaticTasks,func(i,j int)bool{return tr.AutomaticTasks[i].TotalDurationMS>tr.AutomaticTasks[j].TotalDurationMS})
  if len(tr.AutomaticTasks)>150{tr.AutomaticTasks=tr.AutomaticTasks[:150]}
  results=append(results,tr)
 }
 s.mu.Lock()
 if s.devToolsPort==port{s.webView2TaskTraces=results}
 s.mu.Unlock()
 for _,trigger:=range heapTriggers { go s.captureAutomaticHeapSnapshotPair(trigger) }
}


func (s *MonitorService) captureWebView2HeapSnapshotWithRetry(targetID string)(RendererHeapSnapshotResult,error){
 var result RendererHeapSnapshotResult;var err error
 for attempt:=0;attempt<6;attempt++{result,err=s.CaptureWebView2HeapSnapshot(targetID);if err==nil{return result,nil};if !strings.Contains(err.Error(),"已有一次")&&!strings.Contains(err.Error(),"正在采集"){return result,err};time.Sleep(10*time.Second)}
 return result,err
}
func (s *MonitorService) captureWebView2MemoryTraceWithRetry()(RendererMemoryTraceResult,error){
 var result RendererMemoryTraceResult;var err error
 for attempt:=0;attempt<6;attempt++{result,err=s.CaptureWebView2MemoryTrace();if err==nil{return result,nil};if !strings.Contains(err.Error(),"已有一次")&&!strings.Contains(err.Error(),"正在采集"){return result,err};time.Sleep(10*time.Second)}
 return result,err
}


type goHeapSnapshotTrigger struct {
 HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
 TriggeredAt time.Time `json:"triggered_at"`
}
type goHeapSnapshotPairReport struct {
 Version int `json:"version"`
 Trigger goHeapSnapshotTrigger `json:"trigger"`
 Threshold string `json:"threshold"`
 FirstProfile string `json:"first_profile,omitempty"`
 SecondProfile string `json:"second_profile,omitempty"`
 FirstError string `json:"first_error,omitempty"`
 SecondError string `json:"second_error,omitempty"`
 CompletedAt time.Time `json:"completed_at"`
}
func (s *MonitorService) observeGoHeapGrowth(used uint64)bool{
 s.mu.Lock();defer s.mu.Unlock()
 state:=s.goHeapGrowth
 if state.Samples==0{lastSnapshotAt:=state.LastSnapshotAt;state=GoHeapGrowthState{LastHeapAlloc:used,BaselineBytes:used,Samples:1,LastSnapshotAt:lastSnapshotAt};s.goHeapGrowth=state;return false}
 state.Samples++
 if used>=state.LastHeapAlloc{state.GrowthStreak++}else{state.GrowthStreak=0}
 growth:=uint64(0);if used>state.BaselineBytes{growth=used-state.BaselineBytes}
 due:=state.LastSnapshotAt.IsZero()||time.Since(state.LastSnapshotAt)>=6*time.Hour
 trigger:=state.Samples>=4&&state.GrowthStreak>=3&&growth>=64<<20&&due
 if trigger{state.LastSnapshotAt=time.Now();state.BaselineBytes=used;state.Samples=0;state.GrowthStreak=0}
 state.LastHeapAlloc=used;s.goHeapGrowth=state
 return trigger
}
func (s *MonitorService) captureAutomaticGoHeapProfilePair(trigger goHeapSnapshotTrigger){
 time.Sleep(2*time.Second)
 s.mu.Lock();logDir:="";if len(s.logDirs)>0{logDir=s.logDirs[0]};s.mu.Unlock()
 if logDir==""||os.MkdirAll(logDir,0o700)!=nil{return}
 stamp:=trigger.TriggeredAt.Format("20060102-150405")
 report:=goHeapSnapshotPairReport{Version:1,Trigger:trigger,Threshold:"Go HeapAlloc 连续 3 个采样区间增长，至少 4 次采样，且相对基线净增长 >= 64 MiB；每 6 小时最多触发一次"}
 firstPath:=filepath.Join(logDir,"my-livehub-goheap-auto-"+stamp+"-first.pprof")
 if file,err:=os.Create(firstPath);err!=nil{report.FirstError=err.Error()}else{err=pprof.WriteHeapProfile(file);closeErr:=file.Close();if err!=nil{report.FirstError=err.Error()}else if closeErr!=nil{report.FirstError=closeErr.Error()}else{report.FirstProfile=firstPath}}
 if report.FirstProfile!=""{time.Sleep(5*time.Minute);secondPath:=filepath.Join(logDir,"my-livehub-goheap-auto-"+stamp+"-second.pprof");if file,err:=os.Create(secondPath);err!=nil{report.SecondError=err.Error()}else{err=pprof.WriteHeapProfile(file);closeErr:=file.Close();if err!=nil{report.SecondError=err.Error()}else if closeErr!=nil{report.SecondError=closeErr.Error()}else{report.SecondProfile=secondPath}}}
 report.CompletedAt=time.Now()
 data,err:=json.MarshalIndent(report,"","  ");if err!=nil{return}
 _=os.WriteFile(filepath.Join(logDir,"my-livehub-goheap-auto-"+stamp+"-report.json"),data,0o600)
 if report.FirstProfile!=""&&report.SecondProfile!=""{pruneAutomaticDiagnosticFiles(logDir,"my-livehub-goheap-auto-",stamp,"")}
}

type webView2NativeSnapshotTrigger struct {
 WebView2PrivateBytes uint64 `json:"webview2_private_bytes"`
 TriggeredAt time.Time `json:"triggered_at"`
}
type webView2NativeSnapshotPairReport struct {
 Version int `json:"version"`
 Trigger webView2NativeSnapshotTrigger `json:"trigger"`
 Threshold string `json:"threshold"`
 FirstSnapshot RendererMemoryTraceResult `json:"first_snapshot"`
 SecondSnapshot RendererMemoryTraceResult `json:"second_snapshot"`
 FirstError string `json:"first_error,omitempty"`
 SecondError string `json:"second_error,omitempty"`
 CompletedAt time.Time `json:"completed_at"`
}
func (s *MonitorService) observeWebView2DOMGrowth(targetID string,nodes,listeners uint64)bool{
 s.mu.Lock();defer s.mu.Unlock()
 if s.webView2DOMGrowth==nil{s.webView2DOMGrowth=make(map[string]WebView2DOMGrowthState)}
 state,ok:=s.webView2DOMGrowth[targetID]
 if !ok{state=WebView2DOMGrowthState{LastNodes:nodes,BaselineNodes:nodes,LastListeners:listeners,BaselineListeners:listeners,Samples:1};s.webView2DOMGrowth[targetID]=state;return false}
 state.Samples++
 if nodes>=state.LastNodes||listeners>=state.LastListeners{state.GrowthStreak++}else{state.GrowthStreak=0}
 nodeGrowth:=uint64(0);if nodes>state.BaselineNodes{nodeGrowth=nodes-state.BaselineNodes}
 listenerGrowth:=uint64(0);if listeners>state.BaselineListeners{listenerGrowth=listeners-state.BaselineListeners}
 due:=state.LastSnapshotAt.IsZero()||time.Since(state.LastSnapshotAt)>=6*time.Hour
 if heapState,ok:=s.webView2HeapGrowth[targetID];ok&&!heapState.LastSnapshotAt.IsZero()&&time.Since(heapState.LastSnapshotAt)<6*time.Hour{due=false}
 trigger:=state.Samples>=4&&state.GrowthStreak>=3&&(nodeGrowth>=500||listenerGrowth>=300)&&due
 if trigger{state.LastSnapshotAt=time.Now();state.BaselineNodes=nodes;state.BaselineListeners=listeners;state.Samples=0;state.GrowthStreak=0}
 state.LastNodes=nodes;state.LastListeners=listeners;s.webView2DOMGrowth[targetID]=state
 return trigger
}
func (s *MonitorService) observeWebView2NativeGrowth(used uint64)bool{
 s.mu.Lock();defer s.mu.Unlock()
 state:=s.webView2NativeGrowth
 if state.Samples==0{lastSnapshotAt:=state.LastSnapshotAt;state=WebView2NativeGrowthState{LastPrivateBytes:used,BaselineBytes:used,Samples:1,LastSnapshotAt:lastSnapshotAt};s.webView2NativeGrowth=state;return false}
 state.Samples++
 if used>=state.LastPrivateBytes{state.GrowthStreak++}else{state.GrowthStreak=0}
 growth:=uint64(0);if used>state.BaselineBytes{growth=used-state.BaselineBytes}
 due:=state.LastSnapshotAt.IsZero()||time.Since(state.LastSnapshotAt)>=6*time.Hour
 trigger:=state.Samples>=4&&state.GrowthStreak>=3&&growth>=96<<20&&due
 if trigger{state.LastSnapshotAt=time.Now();state.BaselineBytes=used;state.Samples=0;state.GrowthStreak=0}
 state.LastPrivateBytes=used;s.webView2NativeGrowth=state
 return trigger
}
func (s *MonitorService) captureAutomaticNativeMemoryTracePair(trigger webView2NativeSnapshotTrigger){
 time.Sleep(2*time.Second)
 report:=webView2NativeSnapshotPairReport{Version:1,Trigger:trigger,Threshold:"WebView2 全部子进程私有内存连续 3 个采样区间增长，至少 4 次采样，且相对基线净增长 >= 96 MiB；每 6 小时最多触发一次"}
 s.mu.Lock();logDir:="";if len(s.logDirs)>0{logDir=s.logDirs[0]};s.mu.Unlock()
 if logDir==""||os.MkdirAll(logDir,0o700)!=nil{return}
 stamp:=trigger.TriggeredAt.Format("20060102-150405")
 first,err:=s.captureWebView2MemoryTraceWithRetry();if err!=nil{report.FirstError=err.Error()}else{report.FirstSnapshot=first;moveAutoDiagnosticFile(&report.FirstSnapshot.Path,logDir,"webview2-memory-auto-"+stamp+"-first.json")}
 if err==nil{time.Sleep(5*time.Minute);second,secondErr:=s.captureWebView2MemoryTraceWithRetry();if secondErr!=nil{report.SecondError=secondErr.Error()}else{report.SecondSnapshot=second;moveAutoDiagnosticFile(&report.SecondSnapshot.Path,logDir,"webview2-memory-auto-"+stamp+"-second.json")}}
 report.CompletedAt=time.Now()
 data,marshalErr:=json.MarshalIndent(report,"","  ");if marshalErr!=nil{return}
 _=os.WriteFile(filepath.Join(logDir,"webview2-memory-auto-"+stamp+"-report.json"),data,0o600)
 if report.FirstSnapshot.Path!=""&&report.SecondSnapshot.Path!=""{pruneAutomaticDiagnosticFiles(logDir,"webview2-memory-auto-",stamp,"")}
}

type webView2HeapSnapshotTrigger struct {
 TargetID string `json:"target_id"`
 Title string `json:"title"`
 URL string `json:"url"`
 UsedBytes uint64 `json:"used_bytes"`
 WindowName string `json:"window_name"`
 Reason string `json:"reason"`
 TriggeredAt time.Time `json:"triggered_at"`
}
type webView2HeapSnapshotPairReport struct {
 Version int `json:"version"`
 Trigger webView2HeapSnapshotTrigger `json:"trigger"`
 Threshold string `json:"threshold"`
 FirstSnapshot RendererHeapSnapshotResult `json:"first_snapshot"`
 SecondSnapshot RendererHeapSnapshotResult `json:"second_snapshot"`
 FirstError string `json:"first_error,omitempty"`
 SecondError string `json:"second_error,omitempty"`
 CompletedAt time.Time `json:"completed_at"`
 AnalysisPath string `json:"analysis_path,omitempty"`
 AnalysisError string `json:"analysis_error,omitempty"`
 PageTrace *WebView2TaskTrace `json:"page_trace,omitempty"`
}
func (s *MonitorService) observeWebView2HeapGrowth(targetID string,used uint64)bool{
 s.mu.Lock();defer s.mu.Unlock()
 if s.webView2HeapGrowth==nil{s.webView2HeapGrowth=make(map[string]WebView2HeapGrowthState)}
 state,ok:=s.webView2HeapGrowth[targetID]
 if !ok{state=WebView2HeapGrowthState{LastUsedBytes:used,BaselineBytes:used,Samples:1};s.webView2HeapGrowth[targetID]=state;return false}
 state.Samples++
 if used>=state.LastUsedBytes{state.GrowthStreak++}else{state.GrowthStreak=0}
 growth:=uint64(0);if used>state.BaselineBytes{growth=used-state.BaselineBytes}
 due:=state.LastSnapshotAt.IsZero()||time.Since(state.LastSnapshotAt)>=6*time.Hour
 if domState,ok:=s.webView2DOMGrowth[targetID];ok&&!domState.LastSnapshotAt.IsZero()&&time.Since(domState.LastSnapshotAt)<6*time.Hour{due=false}
 trigger:=state.Samples>=4&&state.GrowthStreak>=3&&growth>=32<<20&&due
 if trigger{state.LastSnapshotAt=time.Now();state.BaselineBytes=used;state.Samples=0;state.GrowthStreak=0}
 state.LastUsedBytes=used;s.webView2HeapGrowth[targetID]=state
 return trigger
}
func (s *MonitorService) captureAutomaticHeapSnapshotPair(trigger webView2HeapSnapshotTrigger){
 time.Sleep(2*time.Second)
 report:=webView2HeapSnapshotPairReport{Version:1,Trigger:trigger,Threshold:"JS Heap 连续增长 >= 32 MiB，或 DOM 节点增长 >= 500，或 JS 事件监听器增长 >= 300；至少 4 次采样且连续 3 次增长；每页面每 6 小时最多触发一次"}
 s.mu.Lock();logDir:="";if len(s.logDirs)>0{logDir=s.logDirs[0]};s.mu.Unlock()
 if logDir==""||os.MkdirAll(logDir,0o700)!=nil{return}
 stamp:=trigger.TriggeredAt.Format("20060102-150405")
 windowKey:=strings.ToLower(strings.TrimSpace(trigger.WindowName));if windowKey==""{windowKey="unknown"}
 windowKey=strings.NewReplacer(" ","-","/","-","\\","-",":","-").Replace(windowKey)
 targetPrefix:=trigger.TargetID[:min(8,len(trigger.TargetID))]
 first,err:=s.captureWebView2HeapSnapshotWithRetry(trigger.TargetID);if err!=nil{report.FirstError=err.Error()}else{report.FirstSnapshot=first;moveAutoDiagnosticFile(&report.FirstSnapshot.Path,logDir,"webview2-heap-auto-"+stamp+"-"+windowKey+"-"+targetPrefix+"-first.heapsnapshot")}
 if err==nil{time.Sleep(5*time.Minute);second,secondErr:=s.captureWebView2HeapSnapshotWithRetry(trigger.TargetID);if secondErr!=nil{report.SecondError=secondErr.Error()}else{report.SecondSnapshot=second;moveAutoDiagnosticFile(&report.SecondSnapshot.Path,logDir,"webview2-heap-auto-"+stamp+"-"+windowKey+"-"+targetPrefix+"-second.heapsnapshot")}}
 if report.FirstSnapshot.Path!=""&&report.SecondSnapshot.Path!="" {
  report.AnalysisPath=filepath.Join(logDir,"webview2-heap-diff-"+stamp+"-"+windowKey+"-"+targetPrefix+".json")
  if analysisErr:=analyzeWebView2HeapSnapshotPair(report.FirstSnapshot.Path,report.SecondSnapshot.Path,report.AnalysisPath);analysisErr!=nil{report.AnalysisError=analysisErr.Error()}
 }
 s.mu.Lock();for i:=range s.webView2TaskTraces{if s.webView2TaskTraces[i].TargetID==trigger.TargetID{copyTrace:=s.webView2TaskTraces[i];report.PageTrace=&copyTrace;break}};s.mu.Unlock()
 report.CompletedAt=time.Now()
 data,marshalErr:=json.MarshalIndent(report,"","  ");if marshalErr!=nil{return}
 _=os.WriteFile(filepath.Join(logDir,"webview2-heap-auto-"+stamp+"-"+windowKey+"-"+targetPrefix+"-report.json"),data,0o600)
 if report.FirstSnapshot.Path!=""&&report.SecondSnapshot.Path!=""{pruneAutomaticDiagnosticFiles(logDir,"webview2-heap-auto-",stamp,windowKey);pruneAutomaticDiagnosticFiles(logDir,"webview2-heap-diff-",stamp,windowKey)}
}

func moveAutoDiagnosticFile(path *string,logDir,newName string){
 if path==nil||*path==""{return};newPath:=filepath.Join(logDir,newName);if os.Rename(*path,newPath)==nil{*path=newPath}
}
func pruneAutomaticDiagnosticFiles(logDir,prefix,keepStamp,scope string){
 entries,err:=os.ReadDir(logDir);if err!=nil{return}
 for _,entry:=range entries{if entry.IsDir(){continue};name:=entry.Name();if !strings.HasPrefix(name,prefix)||strings.Contains(name,keepStamp){continue};if scope!=""&&!strings.Contains(name,"-"+scope+"-"){continue};_ = os.Remove(filepath.Join(logDir,name))}
}

func parseWebView2CPUProfile(raw json.RawMessage,tr *WebView2TaskTrace){
 var root map[string]any;if json.Unmarshal(raw,&root)!=nil{return};prof,_:=root["profile"].(map[string]any);if prof==nil{prof=root}
 nodes,_:=prof["nodes"].([]any);samples,_:=prof["samples"].([]any);deltas,_:=prof["timeDeltas"].([]any)
 start,_:=prof["startTime"].(float64);end,_:=prof["endTime"].(float64);if end>start{tr.CPUProfileDurationMS=(end-start)/1000}
 nodeByID:=make(map[int]map[string]any,len(nodes));parents:=make(map[int]int)
 for _,v:=range nodes{if n,ok:=v.(map[string]any);ok{id:=intNumber(n["id"]);nodeByID[id]=n;children,_:=n["children"].([]any);for _,child:=range children{if idValue,ok:=child.(float64);ok{parents[int(idValue)]=id}}}}
 type timing struct{count int;micros float64};byNode:=make(map[int]timing)
 for i,v:=range samples{n,ok:=v.(float64);if !ok{continue};t:=byNode[int(n)];t.count++;if i<len(deltas){if d,ok:=deltas[i].(float64);ok{t.micros+=d}};byNode[int(n)]=t}
 for id,n:=range nodeByID{t:=byNode[id];if t.count==0{continue};cf,_:=n["callFrame"].(map[string]any);if cf==nil{continue}
 fn,_:=cf["functionName"].(string);source,_:=cf["url"].(string)
 tr.TaskFrames=append(tr.TaskFrames,WebView2TaskFrame{FunctionName:fn,URL:source,LineNumber:intNumber(cf["lineNumber"]),ColumnNumber:intNumber(cf["columnNumber"]),SelfTimeMS:t.micros/1000,Samples:t.count,CallStack:webView2CPUCallStack(id,nodeByID,parents)})
 }
}
func webView2CPUCallStack(id int,nodes map[int]map[string]any,parents map[int]int)[]WebView2CallFrame{
 stack:=make([]WebView2CallFrame,0,8);for depth:=0;id!=0&&depth<64;depth++{node:=nodes[id];if node==nil{break};cf,_:=node["callFrame"].(map[string]any);if cf!=nil{fn,_:=cf["functionName"].(string);u,_:=cf["url"].(string);stack=append(stack,WebView2CallFrame{FunctionName:fn,URL:u,LineNumber:intNumber(cf["lineNumber"]),ColumnNumber:intNumber(cf["columnNumber"])})};id=parents[id]}
 for i,j:=0,len(stack)-1;i<j;i,j=i+1,j-1{stack[i],stack[j]=stack[j],stack[i]};return stack
}
func parseWebView2AllocationProfile(raw json.RawMessage,tr *WebView2TaskTrace){
 var root map[string]any;if json.Unmarshal(raw,&root)!=nil{return};prof,_:=root["profile"].(map[string]any);if prof==nil{prof=root}
 samples,_:=prof["samples"].([]any);tr.AllocationSampleCount=len(samples);if head,ok:=prof["head"].(map[string]any);ok{walkWebView2AllocationNode(head,tr,[]WebView2CallFrame{})}
}
func walkWebView2AllocationNode(node map[string]any,tr *WebView2TaskTrace,parentStack []WebView2CallFrame){
 cf,_:=node["callFrame"].(map[string]any);stack:=append([]WebView2CallFrame(nil),parentStack...)
 if cf!=nil{fn,_:=cf["functionName"].(string);u,_:=cf["url"].(string);stack=append(stack,WebView2CallFrame{FunctionName:fn,URL:u,LineNumber:intNumber(cf["lineNumber"]),ColumnNumber:intNumber(cf["columnNumber"])})}
 size:=uint64(intNumber(node["selfSize"]));if size>0&&len(stack)>0{leaf:=stack[len(stack)-1];tr.AllocationTotalBytes+=size;tr.AllocationSites=append(tr.AllocationSites,WebView2AllocationSite{FunctionName:leaf.FunctionName,URL:leaf.URL,LineNumber:leaf.LineNumber,ColumnNumber:leaf.ColumnNumber,AllocatedBytes:size,CallStack:stack})}
 children,_:=node["children"].([]any);for _,v:=range children{if child,ok:=v.(map[string]any);ok{walkWebView2AllocationNode(child,tr,stack)}}
}


// collectWebView2AutomaticTasks samples timer/observer callback counters every
// five seconds without running CPU or allocation profilers. This gives the
// operation trace the same time resolution as per-Renderer Private Bytes.
func (s *MonitorService) shouldSampleWebView2Allocations(targetID string, rendererPID uint32, pageGrowthCandidate bool, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	growth, ok := s.rendererMemoryGrowth[rendererPID]
	if (!ok || !growth.Sustained) && !pageGrowthCandidate { return false }
	if s.webView2AllocationSampleAt == nil { s.webView2AllocationSampleAt = make(map[string]time.Time) }
	key := targetID
	if last := s.webView2AllocationSampleAt[key]; !last.IsZero() && now.Sub(last) < 30*time.Second { return false }
	s.webView2AllocationSampleAt[key] = now
	return true
}

func (s *MonitorService) retainWebView2PageGrowthCandidate(targetID string, detected bool, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.webView2PageGrowthCandidateUntil == nil { s.webView2PageGrowthCandidateUntil = make(map[string]time.Time) }
	if detected { s.webView2PageGrowthCandidateUntil[targetID] = now.Add(30 * time.Minute) }
	until, ok := s.webView2PageGrowthCandidateUntil[targetID]
	if !ok || !until.After(now) { delete(s.webView2PageGrowthCandidateUntil, targetID); return false }
	return true
}

func addTraceError(trace *WebView2TaskTrace, message string) {
	if trace == nil || message == "" { return }
	if trace.Error != "" { trace.Error += "; " }
	trace.Error += message
}

func (s *MonitorService) recordWebView2TaskTraceCollectorError(port int, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.devToolsPort != port { return }
	traces := make([]WebView2TaskTrace, 0, len(s.webView2TaskTraces)+1)
	for _, trace := range s.webView2TaskTraces { if trace.TargetID != "__collector__" { traces = append(traces, trace) } }
	traces = append(traces, WebView2TaskTrace{CapturedAt: time.Now(), TargetID: "__collector__", WindowName: "采集器诊断", MappingStatus: "collector", Error: message})
	s.webView2TaskTraces = traces
}

func (s *MonitorService) collectWebView2AutomaticTasks() {
	s.mu.Lock()
	port := s.devToolsPort
	attrs := append([]WebView2PageAttribution(nil), s.webView2PageAttributions...)
	existing := append([]WebView2TaskTrace(nil), s.webView2TaskTraces...)
	s.mu.Unlock()
	if port <= 0 { s.recordWebView2TaskTraceCollectorError(port, "WebView2 DevTools 端口尚未配置"); return }
	if !s.acquireWebView2Capture(port, 3*time.Second) { s.recordWebView2TaskTraceCollectorError(port, "DevTools 采集锁被其他采集任务占用，本轮自动操作采样已跳过"); return }
	defer s.releaseWebView2Capture()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil { s.recordWebView2TaskTraceCollectorError(port, "创建 DevTools Target 请求失败: "+err.Error()); return }
	resp, err := (&http.Client{Timeout: 2*time.Second}).Do(req)
	if err != nil { s.recordWebView2TaskTraceCollectorError(port, "读取 DevTools Target 列表失败: "+err.Error()); return }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { s.recordWebView2TaskTraceCollectorError(port, fmt.Sprintf("DevTools Target 列表返回 HTTP %d", resp.StatusCode)); return }
	var targets []devToolsTarget
	if json.NewDecoder(resp.Body).Decode(&targets) != nil { s.recordWebView2TaskTraceCollectorError(port, "DevTools Target 列表 JSON 解析失败"); return }

	byTarget := make(map[string]WebView2PageAttribution, len(attrs))
	for _, item := range attrs { byTarget[item.TargetID] = item }
	byExisting := make(map[string]WebView2TaskTrace, len(existing))
	for _, item := range existing { byExisting[item.TargetID] = item }
	results := make([]WebView2TaskTrace, 0, len(targets))
	expression := `({version:window.__mhlTaskTrace&&window.__mhlTaskTrace.version,tasks:Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.tasks)||[]).map(([,t])=>({kind:t.kind,name:t.name,count:t.count,total_duration_ms:t.total_duration_ms,max_duration_ms:t.max_duration_ms,last_at:t.last_at,schedule_stack:t.schedule_stack,created_count:t.created_count||0,cleared_count:t.cleared_count||0,active_count:t.active_count||0})),components:Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.components)||[]).map(([,c])=>c),resources:Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.resources)||[]).map(([,r])=>r)})`
	for _, target := range targets {
		if target.Type != "page" || target.WebSocketDebuggerURL == "" || strings.Contains(target.URL, "#/memory-trace") { continue }
		attr, ok := byTarget[target.ID]
		if !ok { attr = WebView2PageAttribution{TargetID: target.ID, Title: target.Title, URL: target.URL, WindowName: classifyWebView2Window(target.Title, target.URL), MappingStatus: "unmapped", MappingDiagnostics: WebView2FrameMappingDiagnostics{Stage: "waiting_for_frame_pid_mapping", Error: "页面数据已采集，但尚未获得 Chromium Frame → Renderer PID 映射"}} }
		if attr.WindowName == "" || attr.WindowName == "unknown" { attr.WindowName = classifyWebView2Window(target.Title, target.URL) }
		if attr.WindowName == "" || attr.WindowName == "unknown" { attr.WindowName = "unclassified-webview" }
		u, parseErr := url.Parse(target.WebSocketDebuggerURL)
		if parseErr != nil { results = append(results, WebView2TaskTrace{CapturedAt: time.Now(), TargetID: target.ID, Title: target.Title, URL: target.URL, WindowName: attr.WindowName, RendererPID: attr.RendererPID, ProcessType: attr.ProcessType, MappingStatus: attr.MappingStatus, Error: "页面 WebSocket 地址解析失败: " + parseErr.Error()}); continue }
		u.Host = fmt.Sprintf("127.0.0.1:%d", port)
		headers := http.Header{}
		headers.Set("Origin", "http://localhost")
		conn, _, dialErr := (&websocket.Dialer{HandshakeTimeout: time.Second}).DialContext(ctx, u.String(), headers)
		if dialErr != nil {
			tr := WebView2TaskTrace{CapturedAt: time.Now(), TargetID: target.ID, Title: target.Title, URL: target.URL, WindowName: attr.WindowName, RendererPID: attr.RendererPID, ProcessType: attr.ProcessType, MappingStatus: attr.MappingStatus, Error: "连接页面 DevTools 失败: " + dialErr.Error(), AutomaticTasks: []WebView2AutomaticTask{}, ComponentLifetimes: []WebView2ComponentLifetime{}, ResourceLifetimes: []WebView2ResourceLifetime{}, AllocationSites: []WebView2AllocationSite{}}
			results = append(results, tr); continue
		}
		conn.SetReadLimit(2 << 20)
		tr, hasPrevious := byExisting[target.ID]
		if !hasPrevious { tr = WebView2TaskTrace{TargetID: target.ID, TaskFrames: []WebView2TaskFrame{}, AllocationSites: []WebView2AllocationSite{}, AutomaticTasks: []WebView2AutomaticTask{}, ComponentLifetimes: []WebView2ComponentLifetime{}, ResourceLifetimes: []WebView2ResourceLifetime{}} }
		tr.CapturedAt = time.Now()
		tr.Title, tr.URL, tr.WindowName = target.Title, target.URL, attr.WindowName
		tr.RendererPID, tr.ProcessType, tr.MappingStatus = attr.RendererPID, attr.ProcessType, attr.MappingStatus
		tr.Error = ""
		tr.JSHeapUsedBytes, tr.DOMDocuments, tr.DOMNodes, tr.DOMEventListeners = 0, 0, 0, 0
		tr.InstrumentationReady = false
		tr.TaskFrames = []WebView2TaskFrame{}
		tr.AllocationSites = []WebView2AllocationSite{}
		tr.AutomaticTasks = []WebView2AutomaticTask{}
		tr.ComponentLifetimes = []WebView2ComponentLifetime{}
		tr.ResourceLifetimes = []WebView2ResourceLifetime{}
		if attr.MappingStatus != "exact-frame" && attr.MappingDiagnostics.Error != "" { addTraceError(&tr, "Renderer PID 映射待解决: " + attr.MappingDiagnostics.Error) }
		heapRaw, heapErr := sendDevToolsCommand(conn, 1, "Runtime.getHeapUsage", map[string]any{})
		domRaw, domErr := sendDevToolsCommand(conn, 2, "Memory.getDOMCounters", map[string]any{})
		raw, evalErr := sendDevToolsCommand(conn, 3, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true})
		value := map[string]any{}
		if evalErr != nil {
			addTraceError(&tr, "自动任务埋点读取失败: " + evalErr.Error())
		} else {
			var root map[string]any
			if json.Unmarshal(raw, &root) != nil {
				addTraceError(&tr, "自动任务埋点返回值解析失败")
			} else {
				remote, _ := root["result"].(map[string]any)
				if exception, ok := remote["exceptionDetails"]; ok && exception != nil {
					addTraceError(&tr, fmt.Sprintf("自动任务埋点执行异常: %v", exception))
				} else if snapshot, ok := remote["value"].(map[string]any); ok {
					value = snapshot
				}
			}
		}
		version, versionOK := value["version"].(float64)
		tr.InstrumentationReady = versionOK && int(version) == 5
		if !tr.InstrumentationReady { addTraceError(&tr, "页面自动操作埋点未就绪或版本不匹配（要求 version=5）") }
		tr.AllocationSites = make([]WebView2AllocationSite, 0)
		tr.AllocationSampleCount, tr.AllocationTotalBytes = 0, 0
		tr.AllocationSamplingActive, tr.AllocationSamplingCaptured = false, false
		pageGrowthCandidate := false
		if heapErr == nil {
			var heap struct { UsedSize uint64 `json:"usedSize"` }
			if json.Unmarshal(heapRaw, &heap) == nil { tr.JSHeapUsedBytes = heap.UsedSize; if heap.UsedSize > 0 && s.observeWebView2HeapGrowth(target.ID, heap.UsedSize) { pageGrowthCandidate = true } } else { addTraceError(&tr, "JS Heap 返回值解析失败") }
		} else { addTraceError(&tr, "JS Heap 读取失败: " + heapErr.Error()) }
		if domErr == nil {
			var dom struct { Documents int `json:"documents"`; Nodes int `json:"nodes"`; JSEventListeners int `json:"jsEventListeners"` }
			if json.Unmarshal(domRaw, &dom) == nil { tr.DOMDocuments, tr.DOMNodes, tr.DOMEventListeners = dom.Documents, dom.Nodes, dom.JSEventListeners; if s.observeWebView2DOMGrowth(target.ID, uint64(max(0, dom.Nodes)), uint64(max(0, dom.JSEventListeners))) { pageGrowthCandidate = true } } else { addTraceError(&tr, "DOM 计数返回值解析失败") }
		} else { addTraceError(&tr, "DOM 计数读取失败: " + domErr.Error()) }
		pageGrowthCandidate = s.retainWebView2PageGrowthCandidate(target.ID, pageGrowthCandidate, time.Now())
		tr.AutomaticTasks = make([]WebView2AutomaticTask, 0)
		tr.ResourceLifetimes = make([]WebView2ResourceLifetime, 0)
		if values, ok := value["tasks"].([]any); ok {
			for _, item := range values {
				data, _ := json.Marshal(item)
				var task WebView2AutomaticTask
				if json.Unmarshal(data, &task) == nil { tr.AutomaticTasks = append(tr.AutomaticTasks, task) }
			}
		}
		tr.ComponentLifetimes = make([]WebView2ComponentLifetime, 0)
		if values, ok := value["components"].([]any); ok {
			for _, item := range values {
				data, _ := json.Marshal(item)
				var component WebView2ComponentLifetime
				if json.Unmarshal(data, &component) == nil { tr.ComponentLifetimes = append(tr.ComponentLifetimes, component) }
			}
		}
		if values, ok := value["resources"].([]any); ok {
			for _, item := range values {
				data, _ := json.Marshal(item)
				var resource WebView2ResourceLifetime
				if json.Unmarshal(data, &resource) == nil { tr.ResourceLifetimes = append(tr.ResourceLifetimes, resource) }
			}
		}
		if s.shouldSampleWebView2Allocations(target.ID, attr.RendererPID, pageGrowthCandidate, time.Now()) {
			tr.AllocationSamplingActive = true
			if _, sampleErr := sendDevToolsCommand(conn, 4, "HeapProfiler.enable", map[string]any{}); sampleErr == nil {
				if _, sampleErr = sendDevToolsCommand(conn, 5, "HeapProfiler.startSampling", map[string]any{"samplingInterval": 32768}); sampleErr == nil {
					time.Sleep(1200 * time.Millisecond)
					profile, stopErr := sendDevToolsCommand(conn, 6, "HeapProfiler.stopSampling", map[string]any{})
					if stopErr == nil {
						parseWebView2AllocationProfile(profile, &tr)
						tr.AllocationSamplingCaptured = true
						sort.Slice(tr.AllocationSites, func(i, j int) bool { return tr.AllocationSites[i].AllocatedBytes > tr.AllocationSites[j].AllocatedBytes })
						if len(tr.AllocationSites) > 30 { tr.AllocationSites = tr.AllocationSites[:30] }
					} else { addTraceError(&tr, "V8 Allocation Sampling 读取失败: " + stopErr.Error()) }
				} else { addTraceError(&tr, "V8 Allocation Sampling 启动失败: " + sampleErr.Error()) }
				_, _ = sendDevToolsCommand(conn, 7, "HeapProfiler.disable", map[string]any{})
			} else { addTraceError(&tr, "HeapProfiler 启用失败: " + sampleErr.Error()) }
			tr.AllocationSamplingActive = false
		}
		_ = conn.Close()
		results = append(results, tr)
	}
	if len(results) == 0 { results = append(results, WebView2TaskTrace{CapturedAt: time.Now(), TargetID: "__collector__", WindowName: "采集器诊断", MappingStatus: "collector", Error: "DevTools Target 列表中没有可采集的 page 页面"}) }
	s.mu.Lock()
	if s.devToolsPort == port { s.webView2TaskTraces = results }
	s.mu.Unlock()
}
