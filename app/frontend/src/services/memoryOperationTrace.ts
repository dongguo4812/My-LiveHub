import { computed, reactive } from 'vue'
import { GetSystemMetrics } from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'

type Metrics = { at:string; processPrivate:number; webviewPrivate:number; rendererPrivate:number; goHeap:number; jsHeap:number|null; domElements:number }
type Stage = 'before'|'1s'|'5s'|'15s'|'30s'
type Operation = { id:number; at:string; type:string; name:string; path:string; stages:Partial<Record<Stage,Metrics>>; status:'tracking'|'complete' }
type IdleSample = Metrics & { idle:boolean }
const state=reactive({running:false,startedAt:'',endedAt:'',operations:[] as Operation[],idleSamples:[] as IdleSample[],error:''})
const duration=600000, interval=5000
let sampler:ReturnType<typeof setInterval>|undefined,stopper:ReturnType<typeof setTimeout>|undefined,installed=false,nextID=1,lastMetrics:Metrics|undefined
const timers=new Set<ReturnType<typeof setTimeout>>()
function save(){try{localStorage.setItem('my-livehub-memory-trace-v2',JSON.stringify(state))}catch{}}
function jsMetrics(){const p=performance as Performance & {memory?:{usedJSHeapSize?:number}};return {jsHeap:typeof p.memory?.usedJSHeapSize==='number'?p.memory.usedJSHeapSize:null,domElements:document.getElementsByTagName('*').length}}
async function readMetrics():Promise<Metrics>{const m=await GetSystemMetrics();return {at:new Date().toISOString(),processPrivate:Number(m.process_private_bytes||0),webviewPrivate:Number(m.webview2_private_bytes||0),rendererPrivate:Number(m.webview2_renderer_private_bytes||0),goHeap:Number(m.go_heap_alloc_bytes||0),...jsMetrics()}}
function cleanLabel(value:string){return value.replace(/\s+/g,' ').trim().slice(0,120)}
function label(target:EventTarget|null){if(!(target instanceof Element))return '';const el=target.closest('button,[role="button"],[role="combobox"],[role="menuitem"],a,input,textarea,select,[role="switch"],[role="tab"],.el-select,.el-switch');if(!(el instanceof HTMLElement)||el.closest('[data-trace-control]'))return '';const text=el.innerText||el.getAttribute('aria-label')||el.getAttribute('title')||(el as HTMLInputElement).value||el.getAttribute('placeholder')||el.tagName;return cleanLabel(text)}
function later(ms:number,fn:()=>void){const t=setTimeout(()=>{timers.delete(t);fn()},ms);timers.add(t)}
async function capture(op:Operation,stage:Stage){try{const metrics=await readMetrics();op.stages[stage]=metrics;if(stage==='30s')op.status='complete';save()}catch(e){state.error=e instanceof Error?e.message:String(e)}}
function record(type:string,name:string){if(!state.running||!name)return;const op:Operation={id:nextID++,at:new Date().toISOString(),type,name,path:location.hash||'/',stages:{},status:'tracking'};if(lastMetrics)op.stages.before={...lastMetrics};state.operations.push(op);if(state.operations.length>500)state.operations.shift();if(!op.stages.before)void capture(op,'before');for(const [ms,stage] of [[1000,'1s'],[5000,'5s'],[15000,'15s'],[30000,'30s']] as [number,Stage][]){later(ms,()=>{if(state.running||stage==='30s')void capture(op,stage)})}save()}
function install(){if(installed)return;installed=true;document.addEventListener('click',e=>record('点击',label(e.target)),true);document.addEventListener('change',e=>record('输入变化',label(e.target)),true);let path=location.hash;window.addEventListener('hashchange',()=>{if(path!==location.hash)record('页面切换',location.hash||'/');path=location.hash})}
async function sampleIdle(){try{lastMetrics=await readMetrics();state.idleSamples.push({...lastMetrics,idle:true});if(state.idleSamples.length>150)state.idleSamples.shift();save()}catch(e){state.error=e instanceof Error?e.message:String(e)}}
async function finish(){try{await sampleIdle()}finally{state.running=false;state.endedAt=new Date().toISOString();if(sampler)clearInterval(sampler);if(stopper)clearTimeout(stopper);sampler=undefined;stopper=undefined;for(const t of timers)clearTimeout(t);timers.clear();save()}}
async function start(){if(state.running)return;state.operations=[];state.idleSamples=[];state.error='';nextID=1;lastMetrics=undefined;state.startedAt=new Date().toISOString();state.endedAt='';state.running=true;try{lastMetrics=await readMetrics()}catch(e){state.error=e instanceof Error?e.message:String(e)}install();record('开始检测',`检测开始：${location.hash||'/'}`);sampler=setInterval(()=>void sampleIdle(),interval);stopper=setTimeout(()=>void finish(),duration);save()}
function stop(){if(state.running)void finish()}
function exportJSON(){const data=JSON.stringify({format:'My-LiveHub operation-memory-correlation v2',startedAt:state.startedAt,endedAt:state.endedAt||new Date().toISOString(),operationStagesMs:[0,1000,5000,15000,30000],idleSampleIntervalMs:interval,operations:state.operations,idleSamples:state.idleSamples,notes:{jsHeap:'performance.memory.usedJSHeapSize; null means unavailable in this WebView2 runtime',domElements:'document element count, not native DOM node/listener counters',externalStringData:'not available as a lightweight live metric; requires a dedicated heap snapshot'},},null,2);const url=URL.createObjectURL(new Blob([data],{type:'application/json'}));const a=document.createElement('a');a.href=url;a.download='my-livehub-memory-trace.json';a.click();URL.revokeObjectURL(url)}
export const traceState=state
export const elapsedSeconds=computed(()=>state.startedAt?Math.max(0,Math.floor(((state.endedAt?Date.parse(state.endedAt):Date.now())-Date.parse(state.startedAt))/1000)):0)
export const startMemoryTrace=start,stopMemoryTrace=stop,exportMemoryTrace=exportJSON
export function operationDelta(op:Operation,stage:Stage,key:'processPrivate'|'webviewPrivate'|'rendererPrivate'|'goHeap'|'jsHeap'|'domElements'){const a=op.stages.before?.[key],b=op.stages[stage]?.[key];return typeof a==='number'&&typeof b==='number'?b-a:null}
export function operationSummary(op:Operation){const d=operationDelta(op,'30s','rendererPrivate')??operationDelta(op,'30s','webviewPrivate')??operationDelta(op,'30s','processPrivate');return d}
