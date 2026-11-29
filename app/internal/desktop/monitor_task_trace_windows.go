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

const webView2TaskInstrumentation = `(() => {
 if (window.__mhlTaskTrace && window.__mhlTaskTrace.version === 2) return true;
 const state = {version:2,tasks:new Map()};
 const stack = () => {
  try { return ((new Error()).stack || "").split("\n").slice(2).join("\\n").slice(0,8192); }
  catch (_) { return ""; }
 };
 const wrap = (kind, callback, scheduleStack) => {
  if (typeof callback !== "function") return callback;
  const name = callback.name || "(anonymous)";
  return function(...args) {
   const started = performance.now();
   try { return callback.apply(this,args); }
   finally {
    const duration = Math.max(0,performance.now()-started);
    const key = kind+"|"+name+"|"+scheduleStack;
    let item = state.tasks.get(key);
    if (!item && state.tasks.size < 300) {
     item={kind,name,count:0,total_duration_ms:0,max_duration_ms:0,last_at:0,schedule_stack:scheduleStack};
     state.tasks.set(key,item);
    }
    if (item) { item.count++;item.total_duration_ms+=duration;item.max_duration_ms=Math.max(item.max_duration_ms,duration);item.last_at=Date.now(); }
   }
  };
 };
 const si=window.setInterval,st=window.setTimeout,raf=window.requestAnimationFrame;
 window.setInterval=function(fn,delay,...args){return si.call(this,wrap("setInterval",fn,stack()),delay,...args)};
 window.setTimeout=function(fn,delay,...args){return st.call(this,wrap("setTimeout",fn,stack()),delay,...args)};
 if(raf)window.requestAnimationFrame=function(fn){return raf.call(this,wrap("requestAnimationFrame",fn,stack()))};
 if(window.requestIdleCallback){const f=window.requestIdleCallback;window.requestIdleCallback=function(fn,options){return f.call(this,wrap("requestIdleCallback",fn,stack()),options)}}
 if(window.queueMicrotask){const f=window.queueMicrotask;window.queueMicrotask=function(fn){return f.call(this,wrap("queueMicrotask",fn,stack()))}}
 for(const [kind,Native] of [["MutationObserver",window.MutationObserver],["ResizeObserver",window.ResizeObserver],["IntersectionObserver",window.IntersectionObserver]]){
  if(!Native)continue;
  try{window[kind]=class extends Native{constructor(fn){super(wrap(kind,fn,stack()))}}}catch(_){}
 }
 window.__mhlTaskTrace=state;
 return true;
})()`;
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
 ctx,cancel:=context.WithTimeout(context.Background(),18*time.Second)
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
 for _,target:=range targets {
  if target.Type!="page"||target.WebSocketDebuggerURL==""{continue}
  tr:=WebView2TaskTrace{CapturedAt:time.Now(),TargetID:target.ID,Title:target.Title,URL:target.URL,WindowName:classifyWebView2Window(target.Title,target.URL),MappingStatus:"unmapped",TaskFrames:[]WebView2TaskFrame{},AllocationSites:[]WebView2AllocationSite{},AutomaticTasks:[]WebView2AutomaticTask{}}
  if a,ok:=byTarget[target.ID];ok{tr.WindowName=a.WindowName;tr.RendererPID=a.RendererPID;tr.ProcessType=a.ProcessType;tr.MappingStatus=a.MappingStatus}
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
  _,instrumentErr:=command("Runtime.evaluate",map[string]any{"expression":webView2TaskInstrumentation,"returnByValue":true})
  addError("自动任务埋点安装失败",instrumentErr)
  cpuStarted,heapStarted:=false,false
  if cpuEnableErr==nil{_,e=command("Profiler.start",map[string]any{});if e==nil{cpuStarted=true}else{addError("CPU Profiler 启动失败",e)}}
  if heapEnableErr==nil{_,e=command("HeapProfiler.startSampling",map[string]any{"samplingInterval":32768});if e==nil{heapStarted=true}else{addError("HeapProfiler 启动失败",e)}}
  if cpuStarted||heapStarted{time.Sleep(2*time.Second)}
  if cpuStarted{profile,e:=command("Profiler.stop",map[string]any{});if e==nil{parseWebView2CPUProfile(profile,&tr);tr.CPUProfileCaptured=true}else{addError("CPU Profile 读取失败",e)}}
  if heapStarted{profile,e:=command("HeapProfiler.stopSampling",map[string]any{});if e==nil{parseWebView2AllocationProfile(profile,&tr);tr.AllocationSamplingCaptured=true}else{addError("Allocation Profile 读取失败",e)}}
  taskExpression:=`Array.from((window.__mhlTaskTrace&&window.__mhlTaskTrace.tasks)||[]).map(([,t])=>({kind:t.kind,name:t.name,count:t.count,total_duration_ms:t.total_duration_ms,max_duration_ms:t.max_duration_ms,last_at:t.last_at,schedule_stack:t.schedule_stack}))`
  taskRaw,taskErr:=command("Runtime.evaluate",map[string]any{"expression":taskExpression,"returnByValue":true})
  if taskErr==nil{
   var root map[string]any
   if json.Unmarshal(taskRaw,&root)==nil{
    remote,_:=root["result"].(map[string]any)
    if exception,ok:=remote["exceptionDetails"];ok&&exception!=nil{addError("自动任务快照执行失败",fmt.Errorf("%v",exception))}else{
     values,_:=remote["value"].([]any)
     for _,v:=range values{b,_:=json.Marshal(v);var task WebView2AutomaticTask;if json.Unmarshal(b,&task)==nil{tr.AutomaticTasks=append(tr.AutomaticTasks,task)}}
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
