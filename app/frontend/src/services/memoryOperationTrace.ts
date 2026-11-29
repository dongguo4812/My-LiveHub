import { reactive } from 'vue'
import { GetSystemMetrics } from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'

type CallFrame = { function_name:string; url:string; line_number:number; column_number:number }
type TaskTrace = {
  js_heap_used_bytes:number; dom_documents:number; dom_nodes:number; dom_event_listeners:number;
  heap_snapshot_triggered:boolean; instrumentation_ready:boolean; captured_at:string; target_id:string; title:string; url:string;
  window_name:string; renderer_pid:number; process_type:string; mapping_status:string;
  cpu_profile_active:boolean; cpu_profile_captured:boolean; cpu_profile_duration_ms:number;
  task_frames:{function_name:string;url:string;line_number:number;column_number:number;self_time_ms:number;samples:number;call_stack:CallFrame[]}[];
  allocation_sampling_active:boolean; allocation_sampling_captured:boolean; allocation_sample_count:number;
  allocation_total_bytes:number;
  automatic_tasks:{kind:string;name:string;count:number;total_duration_ms:number;max_duration_ms:number;last_at:number;schedule_stack:string;created_count:number;cleared_count:number;active_count:number}[];
  component_lifetimes:{instance_id:string;name:string;file:string;mounted:number;unmounted:number;active:number;created_at:number;last_at:number}[];
  resource_lifetimes:{kind:string;name:string;source_stack:string;created_count:number;released_count:number;active_count:number;created_at:number;last_at:number}[];
  allocation_sites:{function_name:string;url:string;line_number:number;column_number:number;allocated_bytes:number;call_stack:CallFrame[]}[];
  error?:string
}
type PageAttribution = {
  captured_at:string;target_id:string;title:string;url:string;window_name:string;
  renderer_pid:number;process_type:string;mapping_status:string;frame_id:string;mapping_diagnostics:any;
  error?:string
}
type RendererProcess = {pid:number;parent_pid:number;process_type:string;private_bytes:number;working_set_bytes:number}
type RendererGrowth = {pid:number;parent_pid:number;private_bytes:number;initial_private_bytes:number;growth_since_start_bytes:number;baseline_bytes:number;net_growth_bytes:number;delta_bytes:number;samples:number;positive_delta_streak:number;duration_seconds:number;sustained:boolean;history:{at:string;private_bytes:number;delta_bytes:number}[]}
type TaskActivity = {renderer_pid:number;target_id:string;window_name:string;url:string;mapping_status:string;kind:string;name:string;count_delta:number;created_delta:number;cleared_delta:number;active_count:number;created_count:number;cleared_count:number;schedule_stack:string}
type GrowthTaskCandidate = {renderer_pid:number;net_growth_bytes:number;duration_seconds:number;window_name:string;url:string;mapping_status:string;tasks:TaskActivity[];components:ComponentActivity[];resources:ResourceActivity[];allocations:AllocationActivity[];uniqueTaskInWindow:boolean;evidence:string}
type ComponentActivity = {renderer_pid:number;target_id:string;window_name:string;url:string;mapping_status:string;instance_id:string;name:string;file:string;mounted_delta:number;unmounted_delta:number;active:number}
type ResourceActivity = {renderer_pid:number;target_id:string;window_name:string;url:string;mapping_status:string;kind:string;name:string;source_stack:string;created_delta:number;released_delta:number;active_count:number}
type PageMemory = {renderer_pid:number;target_id:string;window_name:string;url:string;mapping_status:string;captured_at:string;js_heap_used_bytes:number;dom_documents:number;dom_nodes:number;dom_event_listeners:number;instrumentation_ready:boolean;allocation_sampling_active:boolean;allocation_sampling_captured:boolean;allocation_sample_count:number;allocation_total_bytes:number;automatic_task_count:number;component_count:number;resource_count:number;error?:string}
type AllocationActivity = {renderer_pid:number;target_id:string;window_name:string;url:string;mapping_status:string;function_name:string;line_number:number;column_number:number;allocated_bytes:number;call_stack:CallFrame[]}
type Metrics = { allocationActivity:AllocationActivity[]; pageMemory:PageMemory[]; taskTraces:TaskTrace[]; pageAttributions:PageAttribution[]; rendererProcesses:RendererProcess[]; rendererGrowth:RendererGrowth[]; automaticTaskActivity:TaskActivity[]; growthTaskCandidates:GrowthTaskCandidate[]; componentActivity:ComponentActivity[]; resourceActivity:ResourceActivity[]; at:string }
type OperationEvent = {
  id:number; at:string; type:string; name:string; path:string; selector:string;
  tag:string; role:string; windowName:string
}
type Sample = Metrics & {
  kind:'idle'|'single-operation'|'mixed-operations'; operationName?:string;
  operationNames:string[]; operationEvents:OperationEvent[]; actionCount:number; droppedActionCount:number
}
type Aggregate = {
  type:string; name:string; path:string; selector:string; actionEvents:number;
  sampleWindows:number; lastAt:string; firstAt:string
}
const state=reactive({
  running:false,startedAt:'',endedAt:'',elapsedMs:0,operations:[] as OperationEvent[],
  samples:[] as Sample[],aggregates:[] as Aggregate[],error:'',mixedWindows:0,droppedOperationCount:0,droppedPendingActionCount:0,droppedSampleCount:0
})
const interval=5000, maxEvents=10000, maxSamples=2880
let sampler:ReturnType<typeof setInterval>|undefined,installed=false,nextID=1
let lastMetrics:Metrics|undefined,lastTaskTraceSignature='',startedMonotonic=0
const previousTaskCounts=new Map<string,{count:number;created:number;cleared:number}>()
const previousComponentCounts=new Map<string,{mounted:number;unmounted:number}>()
const previousResourceCounts=new Map<string,{created:number;released:number;active:number}>()
const rendererSessionBaselines=new Map<number,{bytes:number;lastSeen:number}>()
const pendingActions:OperationEvent[]=[]
let pendingActionDropsSinceSample=0
const lastInputAt=new WeakMap<Element,number>()
function save(){}
async function readMetrics():Promise<Metrics>{
  const m=await GetSystemMetrics() as any
  const taskTraces=Array.isArray(m.webview2_task_traces)?m.webview2_task_traces
    .filter((t:any)=>!String(t.url||'').includes('#/memory-trace'))
    .map((t:any)=>({
      ...t,renderer_pid:Number(t.renderer_pid||0),process_type:String(t.process_type||''),
      mapping_status:String(t.mapping_status||'unmapped')
    })):[]
  const pageAttributions=Array.isArray(m.webview2_page_attributions)?m.webview2_page_attributions
    .filter((p:any)=>!String(p.url||'').includes('#/memory-trace'))
    .map((p:any)=>({
      captured_at:String(p.captured_at||''),target_id:String(p.target_id||''),title:String(p.title||''),
      url:String(p.url||''),window_name:String(p.window_name||'unknown'),
      renderer_pid:Number(p.renderer_pid||0),process_type:String(p.process_type||''),
      mapping_status:String(p.mapping_status||'unmapped'),frame_id:String(p.frame_id||''),
      mapping_diagnostics:p.mapping_status==='exact-frame'?undefined:(p.mapping_diagnostics||null),
      error:String(p.error||'')
    })):[]
  const rendererProcesses=Array.isArray(m.webview2_processes)?m.webview2_processes.filter((p:any)=>p.process_type==='renderer').map((p:any)=>({pid:Number(p.pid||0),parent_pid:Number(p.parent_pid||0),process_type:String(p.process_type||''),private_bytes:Number(p.private_bytes||0),working_set_bytes:Number(p.working_set_bytes||0)})):[]
  const currentPids=new Set(rendererProcesses.map((p:any)=>p.pid)),baselineNow=Date.now()
  for(const [pid,baseline] of rendererSessionBaselines)if(!currentPids.has(pid)&&baselineNow-baseline.lastSeen>30_000)rendererSessionBaselines.delete(pid)
  const growthSnapshots=Array.isArray(m.renderer_memory_growth)?m.renderer_memory_growth:[]
  const rendererGrowth=rendererProcesses.map((process:any)=>{const pid=Number(process.pid||0),current=Number(process.private_bytes||0),snapshot=growthSnapshots.find((item:any)=>Number(item.pid)===pid)||{};let baseline=rendererSessionBaselines.get(pid);if(!baseline){baseline={bytes:current,lastSeen:baselineNow};rendererSessionBaselines.set(pid,baseline)}else baseline.lastSeen=baselineNow;const initial=baseline.bytes;return {...snapshot,pid,parent_pid:Number(process.parent_pid||0),private_bytes:current,initial_private_bytes:initial,growth_since_start_bytes:current-initial,net_growth_bytes:Number(snapshot.net_growth_bytes||0),delta_bytes:Number(snapshot.delta_bytes||0),samples:Number(snapshot.samples||0),positive_delta_streak:Number(snapshot.positive_delta_streak||0),duration_seconds:Number(snapshot.duration_seconds||0),sustained:Boolean(snapshot.sustained)}})
  const pageMemory:PageMemory[]=taskTraces.map((t:any)=>({renderer_pid:Number(t.renderer_pid||0),target_id:String(t.target_id||''),window_name:String(t.window_name||''),url:String(t.url||''),mapping_status:String(t.mapping_status||'unmapped'),captured_at:String(t.captured_at||''),js_heap_used_bytes:Number(t.js_heap_used_bytes||0),dom_documents:Number(t.dom_documents||0),dom_nodes:Number(t.dom_nodes||0),dom_event_listeners:Number(t.dom_event_listeners||0),instrumentation_ready:Boolean(t.instrumentation_ready),allocation_sampling_active:Boolean(t.allocation_sampling_active),allocation_sampling_captured:Boolean(t.allocation_sampling_captured),allocation_sample_count:Number(t.allocation_sample_count||0),allocation_total_bytes:Number(t.allocation_total_bytes||0),automatic_task_count:Array.isArray(t.automatic_tasks)?t.automatic_tasks.length:0,component_count:Array.isArray(t.component_lifetimes)?t.component_lifetimes.length:0,resource_count:Array.isArray(t.resource_lifetimes)?t.resource_lifetimes.length:0,error:String(t.error||'')}))
  const allocationActivity:AllocationActivity[]=taskTraces.flatMap((t:any)=>(t.allocation_sites||[]).map((a:any)=>({renderer_pid:Number(t.renderer_pid),target_id:String(t.target_id||''),window_name:String(t.window_name||''),url:String(t.url||''),mapping_status:String(t.mapping_status||'unmapped'),function_name:String(a.function_name||''),line_number:Number(a.line_number||0),column_number:Number(a.column_number||0),allocated_bytes:Number(a.allocated_bytes||0),call_stack:Array.isArray(a.call_stack)?a.call_stack:[]})))
  return {at:new Date().toISOString(),allocationActivity,pageMemory,taskTraces,pageAttributions,rendererProcesses,rendererGrowth,automaticTaskActivity:[],growthTaskCandidates:[],componentActivity:[],resourceActivity:[]}
}
function cleanLabel(value:string){return value.replace(/\s+/g,' ').trim().slice(0,100)}
function selectorFor(element:Element){
  const parts:string[]=[]
  let current:Element|null=element
  for(let depth=0;current&&depth<5;depth++,current=current.parentElement){
    let part=current.tagName.toLowerCase()
    if(current.id){part+='#'+current.id;parts.unshift(part);break}
    const testId=current.getAttribute('data-testid')
    const name=current.getAttribute('name')
    const role=current.getAttribute('role')
    if(testId)part+='[data-testid="'+testId+'"]'
    else if(name)part+='[name="'+name+'"]'
    else if(role)part+='[role="'+role+'"]'
    const classes=Array.from(current.classList).filter(x=>x&&!x.startsWith('el-')).slice(0,2)
    if(classes.length)part+='.'+classes.join('.')
    parts.unshift(part)
  }
  return parts.join(' > ').slice(0,300)
}
function describeTarget(target:EventTarget|null){
  if(!(target instanceof Element))return undefined
  const el=target.closest('button,[role="button"],[role="combobox"],[role="menuitem"],a,input,textarea,select,[role="switch"],[role="tab"],.el-select,.el-switch')
  if(!(el instanceof HTMLElement)||el.closest('[data-trace-control],.trace-page'))return undefined
  const text=el.getAttribute('aria-label')||el.getAttribute('title')||
    el.getAttribute('placeholder')||el.innerText||el.tagName
  return {
    name:cleanLabel(text),selector:selectorFor(el),tag:el.tagName.toLowerCase(),
    role:el.getAttribute('role')||''
  }
}
function record(type:string,target:EventTarget|null,overrideName=''){
  if(!state.running||location.hash.startsWith('#/memory-trace'))return
  const detail=describeTarget(target)
  const name=cleanLabel(overrideName||detail?.name||'')
  if(!name)return
  const event:OperationEvent={
    id:nextID++,at:new Date().toISOString(),type,name,path:location.hash||'/',
    selector:detail?.selector||'',tag:detail?.tag||'',role:detail?.role||'',
    windowName:'main-window'
  }
  state.operations.push(event);pendingActions.push(event)
  if(state.operations.length>maxEvents){state.operations.shift();state.droppedOperationCount++}
  if(pendingActions.length>maxEvents){pendingActions.shift();state.droppedPendingActionCount++;pendingActionDropsSinceSample++}
}
function operationKey(event:OperationEvent){return [event.path,event.name,event.selector].join('|')}
function aggregate(events:OperationEvent[],at:string){
  const grouped=new Map<string,OperationEvent[]>()
  for(const event of events){const key=operationKey(event);const group=grouped.get(key)||[];group.push(event);grouped.set(key,group)}
  for(const group of grouped.values()){
    const first=group[0]
    const types=[...new Set(group.map(event=>event.type))]
    let item=state.aggregates.find(x=>x.path===first.path&&x.selector===first.selector&&x.name===first.name)
    if(!item){item={type:types.join('+'),name:first.name,path:first.path,selector:first.selector,actionEvents:0,sampleWindows:0,lastAt:at,firstAt:first.at};state.aggregates.push(item);if(state.aggregates.length>500)state.aggregates.shift()}
    else item.type=[...new Set((item.type+'+'+types.join('+')).split('+'))].join('+')
    item.actionEvents+=group.length;item.sampleWindows++;item.lastAt=at
  }
}
async function performSample(){
  const hasBaseline=Boolean(lastMetrics)
  const events=hasBaseline?pendingActions.splice(0):[]
  const droppedActionCount=hasBaseline?pendingActionDropsSinceSample:0
  if(hasBaseline)pendingActionDropsSinceSample=0
  try{
    const current=await readMetrics()
    const traceSignature=current.taskTraces.map(t=>t.target_id+':'+t.captured_at).join('|')
    if(traceSignature===lastTaskTraceSignature){
      current.taskTraces=[]
    }else{
      lastTaskTraceSignature=traceSignature
      const activity:TaskActivity[]=[]
      const componentActivity:ComponentActivity[]=[]
      const resourceActivity:ResourceActivity[]=[]
      for(const trace of current.taskTraces){
        if(!trace.target_id)continue
        for(const task of trace.automatic_tasks||[]){
          const key=[trace.target_id,task.kind,task.name,task.schedule_stack].join('|')
          const previous=previousTaskCounts.get(key)
          const count=Number(task.count||0),created=Number(task.created_count||0),cleared=Number(task.cleared_count||0)
          const countDelta=previous?Math.max(0,count-previous.count):0
          const createdDelta=previous?Math.max(0,created-previous.created):0
          const clearedDelta=previous?Math.max(0,cleared-previous.cleared):0
          previousTaskCounts.set(key,{count,created,cleared})
          if(countDelta>0||createdDelta>0||clearedDelta>0||(!previous&&Number(task.active_count||0)>0))activity.push({renderer_pid:trace.renderer_pid,target_id:trace.target_id,window_name:trace.window_name,url:trace.url,mapping_status:trace.mapping_status,kind:task.kind,name:task.name,count_delta:countDelta,created_delta:createdDelta,cleared_delta:clearedDelta,active_count:task.active_count,created_count:task.created_count,cleared_count:task.cleared_count,schedule_stack:task.schedule_stack})
        }
        for(const resource of trace.resource_lifetimes||[]){
          const key=[trace.target_id,resource.kind,resource.name,resource.source_stack].join('|')
          const previous=previousResourceCounts.get(key)
          const created=Number(resource.created_count||0),released=Number(resource.released_count||0),active=Number(resource.active_count||0)
          const createdDelta=previous?Math.max(0,created-previous.created):0
          const releasedDelta=previous?Math.max(0,released-previous.released):0
          const activeDelta=previous?active-previous.active:active
          previousResourceCounts.set(key,{created,released,active})
          if(createdDelta>0||releasedDelta>0||activeDelta!==0)resourceActivity.push({renderer_pid:trace.renderer_pid,target_id:trace.target_id,window_name:trace.window_name,url:trace.url,mapping_status:trace.mapping_status,kind:resource.kind,name:resource.name,source_stack:resource.source_stack,created_delta:createdDelta,released_delta:releasedDelta,active_count:Number(resource.active_count||0)})
        }
        for(const component of trace.component_lifetimes||[]){
          const key=[trace.target_id,component.instance_id].join('|')
          const previous=previousComponentCounts.get(key)
          const mounted=Number(component.mounted||0),unmounted=Number(component.unmounted||0)
          const mountedDelta=previous?Math.max(0,mounted-previous.mounted):0
          const unmountedDelta=previous?Math.max(0,unmounted-previous.unmounted):0
          previousComponentCounts.set(key,{mounted,unmounted})
          if(!previous||mountedDelta>0||unmountedDelta>0)componentActivity.push({renderer_pid:trace.renderer_pid,target_id:trace.target_id,window_name:trace.window_name,url:trace.url,mapping_status:trace.mapping_status,instance_id:component.instance_id,name:component.name,file:component.file,mounted_delta:mountedDelta,unmounted_delta:unmountedDelta,active:component.active})
        }
      }
      current.automaticTaskActivity=activity
      current.componentActivity=componentActivity
      current.resourceActivity=resourceActivity
    }
    current.growthTaskCandidates=current.rendererGrowth.filter(g=>g.sustained).map(g=>{
      const pages=current.pageAttributions.filter(p=>p.renderer_pid===g.pid&&p.mapping_status==='exact-frame')
      const tasks=current.automaticTaskActivity.filter(t=>t.renderer_pid===g.pid)
      const components=current.componentActivity.filter(t=>t.renderer_pid===g.pid)
      const resources=current.resourceActivity.filter(t=>t.renderer_pid===g.pid)
      const allocations=current.allocationActivity.filter(t=>t.renderer_pid===g.pid)
      const page=pages[0]
      const changedSources=tasks.length+resources.length+components.length+allocations.length
      const uniqueTaskInWindow=changedSources===1
      const evidence=allocations.length>0?'已取得该 Renderer 的 V8 Allocation Sampling 调用栈；它能指出 JS 分配热点，但不能单独证明对象被长期保留':uniqueTaskInWindow?'该 Renderer 本采样区间只有一个自动任务/资源/组件来源发生变化；属于单一强关联线索，仍须结合分配证据验证因果':changedSources>1?'该 Renderer 本采样区间有多个自动任务、资源或组件来源同时变化，不能唯一归因':'本采样区间未观察到该 Renderer 的自动任务、资源或分配来源变化'
      return {renderer_pid:g.pid,net_growth_bytes:g.net_growth_bytes,duration_seconds:g.duration_seconds,window_name:page?.window_name||tasks[0]?.window_name||resources[0]?.window_name||'unmapped',url:page?.url||tasks[0]?.url||resources[0]?.url||'',mapping_status:page?.mapping_status||'unmapped',tasks,components,resources,allocations,uniqueTaskInWindow,evidence}
    })
    current.taskTraces=[]
    if(hasBaseline){
      const names=[...new Set(events.map(x=>x.name))]
      const keys=[...new Set(events.map(operationKey))]
      let kind:Sample['kind']='idle',operationName:string|undefined
      if(events.length&&keys.length===1){kind='single-operation';operationName=names[0];aggregate(events,current.at)}
      else if(events.length){kind='mixed-operations';state.mixedWindows++;aggregate(events,current.at)}
      const entry:Sample={
        ...current,kind,operationName,operationNames:names,
        operationEvents:events,actionCount:events.length,droppedActionCount
      }
      state.samples.push(entry)
      if(state.samples.length>maxSamples){state.samples.shift();state.droppedSampleCount++}
    }
    lastMetrics=current
    save()
  }catch(e){
    if(hasBaseline){
      pendingActions.unshift(...events)
      pendingActionDropsSinceSample+=droppedActionCount
    }
    state.error=e instanceof Error?e.message:String(e)
  }
}
let samplingPromise:Promise<void>|undefined
function sample():Promise<void>{
  if(samplingPromise)return samplingPromise
  samplingPromise=performSample().finally(()=>{samplingPromise=undefined})
  return samplingPromise
}
function install(){
  if(installed)return
  installed=true
  document.addEventListener('click',e=>record('点击',e.target),true)
  document.addEventListener('change',e=>record('输入变化',e.target),true)
  document.addEventListener('submit',e=>record('表单提交',e.target),true)
  document.addEventListener('input',e=>{
    const target=e.target
    if(!(target instanceof Element))return
    const now=Date.now()
    if(now-(lastInputAt.get(target)||0)<1000)return
    lastInputAt.set(target,now);record('持续输入',target)
  },true)
  let path=location.hash
  window.addEventListener('hashchange',()=>{
    const next=location.hash
    if(path!==next&&!path.startsWith('#/memory-trace')&&!next.startsWith('#/memory-trace')){
      record('页面切换',null,next||'/')
    }
    path=next
  })
}
async function start(){
  if(state.running)return
  state.operations=[];state.samples=[];state.aggregates=[];state.error='';previousTaskCounts.clear();previousComponentCounts.clear();previousResourceCounts.clear();state.mixedWindows=0;state.droppedOperationCount=0;state.droppedPendingActionCount=0;state.droppedSampleCount=0
  pendingActions.length=0;pendingActionDropsSinceSample=0;nextID=1;lastMetrics=undefined;lastTaskTraceSignature='';rendererSessionBaselines.clear()
  state.startedAt=new Date().toISOString();state.endedAt='';state.elapsedMs=0
  startedMonotonic=performance.now();state.running=true
  try{lastMetrics=await readMetrics()}catch(e){state.error=e instanceof Error?e.message:String(e)}
  install();sampler=setInterval(()=>void sample(),interval);save()
}
async function stop(){
  if(!state.running)return
  if(sampler)clearInterval(sampler)
  sampler=undefined;state.elapsedMs=Math.max(0,performance.now()-startedMonotonic)
  state.endedAt=new Date().toISOString();state.running=false;await sample();if(pendingActions.length||pendingActionDropsSinceSample>0)await sample();save()
}
function exportJSON(){
  const data=JSON.stringify({
    format:'My-LiveHub renderer-private-growth-operation-trace v8',
    startedAt:state.startedAt,endedAt:state.endedAt||null,sampleIntervalMs:interval,retention:{maxSamples,maxEvents,droppedOperationCount:state.droppedOperationCount,droppedPendingActionCount:state.droppedPendingActionCount,droppedSampleCount:state.droppedSampleCount},
    operations:state.operations,
    samples:state.samples.map(s=>({
      at:s.at,allocationActivity:s.allocationActivity,pageMemory:s.pageMemory,taskTraces:s.taskTraces,pageAttributions:s.pageAttributions,rendererProcesses:s.rendererProcesses,rendererGrowth:s.rendererGrowth,automaticTaskActivity:s.automaticTaskActivity,growthTaskCandidates:s.growthTaskCandidates,componentActivity:s.componentActivity,resourceActivity:s.resourceActivity,
      kind:s.kind,operationName:s.operationName,operationNames:s.operationNames,
      operationEvents:s.operationEvents,actionCount:s.actionCount,droppedActionCount:s.droppedActionCount
    })),
    aggregates:state.aggregates.map(a=>({
      type:a.type,name:a.name,path:a.path,selector:a.selector,actionEvents:a.actionEvents,
      sampleWindows:a.sampleWindows,firstAt:a.firstAt,lastAt:a.lastAt
    })),
    mixedWindows:state.mixedWindows,
    notes:{
      processes:'每 5 秒记录每个 Renderer PID 的 Private Bytes 独立序列；较初始增长以本轮追踪首次采样为固定基线，当前增长区间净增单独统计。只把 process_type=renderer 纳入持续增长判定。',
      attribution:'通过 Chromium exact-frame 映射建立 Renderer PID → Target/Frame → 窗口/页面关系；映射失败时保留 unmapped，不猜归属。',
      automaticTasks:'每 5 秒按 Renderer PID + Target 比较自动任务执行/创建/清除计数，记录变化任务的名称、类型和调度调用栈；组件挂载/卸载变化单独记录；同时追踪 EventListener、MutationObserver、ResizeObserver、IntersectionObserver、PerformanceObserver、WebSocket、Worker、BroadcastChannel、AudioContext 等资源的创建/释放和源码栈。',
      limitation:'growthTaskCandidates 展示同一 Renderer 持续增长期间的自动任务关联；单一任务是强时间关联线索，多任务并发则列出全部候选。时间关联不是数学上的因果证明；V8 Allocation Sampling 是分配热点而非保留对象证明；若 Private Bytes 增长但 JS Heap 与 V8 分配热点无法解释，根因可能在 Chromium 原生分配器，需要进一步用 Windows ETW / MemoryInfra 原生分配证据定位。'
    }
  },null,2)
  const url=URL.createObjectURL(new Blob([data],{type:'application/json'}))
  const a=document.createElement('a');a.href=url;a.download='my-livehub-memory-trace.json';a.click();URL.revokeObjectURL(url)
}
export const traceState=state
export function elapsedSeconds(){return state.startedAt?Math.max(0,Math.floor((state.running?performance.now()-startedMonotonic:state.elapsedMs)/1000)):0}
export const startMemoryTrace=start,stopMemoryTrace=stop,exportMemoryTrace=exportJSON
