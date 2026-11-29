type TaskItem={kind:string;name:string;count:number;total_duration_ms:number;max_duration_ms:number;last_at:number;schedule_stack:string;created_count:number;cleared_count:number;active_count:number}
type ComponentItem={instance_id:string;name:string;file:string;mounted:number;unmounted:number;active:number;created_at:number;last_at:number}
type ResourceItem={kind:string;name:string;source_stack:string;created_count:number;released_count:number;active_count:number;created_at:number;last_at:number}
type TraceState={version:number;tasks:Map<string,TaskItem>;components:Map<string,ComponentItem>;resources:Map<string,ResourceItem>}
declare global{interface Window{__mhlTaskTrace?:TraceState}}
const MAX_TASKS=500,MAX_COMPONENTS=500,MAX_RESOURCES=1000
function stackText(){try{return(new Error().stack||'').split('\n').slice(3).join('\n').slice(0,4096)}catch{return''}}
function addTask(kind:string,callback:Function,stack:string,onFinish?:()=>void){if(location.hash.startsWith('#/memory-trace'))return{wrapped:callback,item:undefined,release:()=>{}};const name=callback.name||'(anonymous)',key=kind+'|'+name+'|'+stack;let item=window.__mhlTaskTrace!.tasks.get(key);if(!item&&window.__mhlTaskTrace!.tasks.size<MAX_TASKS){item={kind,name,count:0,total_duration_ms:0,max_duration_ms:0,last_at:0,schedule_stack:stack,created_count:0,cleared_count:0,active_count:0};window.__mhlTaskTrace!.tasks.set(key,item)}if(item){item.created_count++;item.active_count++}let active=true;const wrapped=function(this:unknown,...args:unknown[]){const start=performance.now();try{return callback.apply(this,args)}finally{if(item){const duration=Math.max(0,performance.now()-start);item.count++;item.total_duration_ms+=duration;item.max_duration_ms=Math.max(item.max_duration_ms,duration);item.last_at=Date.now()}if((kind==='setTimeout'||kind==='requestAnimationFrame'||kind==='requestIdleCallback'||kind==='queueMicrotask')&&active&&item){item.active_count=Math.max(0,item.active_count-1);active=false}onFinish?.()}};return{wrapped,item,release:()=>{if(active&&item){item.active_count=Math.max(0,item.active_count-1);item.cleared_count++;active=false}}}}
function trackResource(kind:string,name:string,stack=stackText()){
 if(location.hash.startsWith('#/memory-trace'))return()=>{}
 const state=window.__mhlTaskTrace!,key=kind+'|'+name+'|'+stack
 let item=state.resources.get(key)
 if(!item&&state.resources.size>=MAX_RESOURCES){
  const oldest=[...state.resources.entries()].filter(([,v])=>v.active_count===0).sort((a,b)=>a[1].last_at-b[1].last_at)[0]
  if(oldest)state.resources.delete(oldest[0])
 }
 item=state.resources.get(key)
 if(!item&&state.resources.size<MAX_RESOURCES){const now=Date.now();item={kind,name,source_stack:stack,created_count:0,released_count:0,active_count:0,created_at:now,last_at:now};state.resources.set(key,item)}
 if(item){item.created_count++;item.active_count++;item.last_at=Date.now()}
 let active=true
 return()=>{if(!active)return;active=false;if(item){item.released_count++;item.active_count=Math.max(0,item.active_count-1);item.last_at=Date.now()}}
}
function targetName(target:EventTarget){if(target===window)return'window';if(target===document)return'document';if(target instanceof Element){const id=target.id?'#'+target.id:'';return target.tagName.toLowerCase()+id}return target.constructor?.name||'EventTarget'}
function installEventListenerTracking(){
 const proto=EventTarget.prototype,nativeAdd=proto.addEventListener,nativeRemove=proto.removeEventListener
 type Entry={wrapped:EventListener;dispose:()=>void;signal?:AbortSignal;abortHandler?:()=>void}
 const records=new WeakMap<EventTarget,Map<string,Map<EventListenerOrEventListenerObject,Map<boolean,Entry>>>>()
 const cleanup=(target:EventTarget,type:string,listener:EventListenerOrEventListenerObject,capture:boolean)=>{
  const byType=records.get(target),byListener=byType?.get(type),byCapture=byListener?.get(listener)
  byCapture?.delete(capture);if(byCapture?.size===0)byListener?.delete(listener);if(byListener?.size===0)byType?.delete(type)
 }
 proto.addEventListener=function(type:string,callback:EventListenerOrEventListenerObject|null,options?:boolean|AddEventListenerOptions){
  if(!callback||location.hash.startsWith('#/memory-trace'))return nativeAdd.call(this,type,callback,options)
  const capture=typeof options==='boolean'?options:Boolean(options?.capture),listener=callback
  let byType=records.get(this);if(!byType){byType=new Map();records.set(this,byType)}
  let byListener=byType.get(type);if(!byListener){byListener=new Map();byType.set(type,byListener)}
  let byCapture=byListener.get(listener);if(!byCapture){byCapture=new Map();byListener.set(listener,byCapture)}
  const existing=byCapture.get(capture)
  if(existing)return nativeAdd.call(this,type,existing.wrapped,options)
  const release=trackResource('EventListener',type+' on '+targetName(this),stackText())
  const signal=typeof options==='object'?options.signal:undefined
  let abortHandler:(()=>void)|undefined
  const dispose=()=>{release();if(signal&&abortHandler)nativeRemove.call(signal,'abort',abortHandler);cleanup(this,type,listener,capture)}
  const wrapped:EventListener=function(this:EventTarget,event:Event){
   try{if(typeof listener==='function')listener.call(this,event);else listener.handleEvent.call(listener,event)}
   finally{if(options&&typeof options==='object'&&options.once)dispose()}
  }
  byCapture.set(capture,{wrapped,release,dispose,signal})
  try{nativeAdd.call(this,type,wrapped,options)}catch(error){dispose();throw error}
  if(signal){abortHandler=()=>{release();cleanup(this,type,listener,capture)};const entry=byCapture.get(capture);if(entry)entry.abortHandler=abortHandler;if(signal.aborted)abortHandler();else nativeAdd.call(signal,'abort',abortHandler,{once:true})}
 }
 proto.removeEventListener=function(type:string,callback:EventListenerOrEventListenerObject|null,options?:boolean|EventListenerOptions){
  if(!callback)return nativeRemove.call(this,type,callback,options)
  const capture=typeof options==='boolean'?options:Boolean(options?.capture)
  const entry=records.get(this)?.get(type)?.get(callback)?.get(capture)
  if(!entry)return nativeRemove.call(this,type,callback,options)
  nativeRemove.call(this,type,entry.wrapped,options);entry.dispose()
 }
}
function wrapLifecycleConstructor(name:string,releaseMethod:string,releaseEvent?:string){
 const Native=(window as any)[name];if(typeof Native!=='function'||Native.prototype?.__mhlTraceWrapped)return
 const releases=new WeakMap<object,()=>void>(),nativeMethod=Native.prototype[releaseMethod]
 if(typeof nativeMethod==='function')Native.prototype[releaseMethod]=function(...args:any[]){const result=nativeMethod.apply(this,args);const release=releases.get(this);if(release){if(result&&typeof result.then==='function')void result.finally(release);else release()}return result}
 const Wrapped=new Proxy(Native,{construct(target,args,newTarget){const instance=Reflect.construct(target,args,newTarget);const label=name==='WebSocket'?String(args[0]||''):name==='Worker'?String(args[0]||''):name;const release=trackResource(name,label,stackText());releases.set(instance,release);if(releaseEvent)EventTarget.prototype.addEventListener.call(instance,releaseEvent,release,{once:true});return instance}})
 try{Object.defineProperty(Wrapped,'name',{value:name});Object.defineProperty(Wrapped.prototype,'__mhlTraceWrapped',{value:true});(window as any)[name]=Wrapped}catch{}
}
function install(){
 if(window.__mhlTaskTrace?.version===5)return
 const state:TraceState={version:5,tasks:new Map(),components:new Map(),resources:new Map()};window.__mhlTaskTrace=state
 installEventListenerTracking()
 const nativeFetch=window.fetch.bind(window)
 window.fetch=((input:RequestInfo|URL,init?:RequestInit)=>{const url=typeof input==='string'?input:input instanceof URL?input.href:input.url;const release=trackResource('fetch',url,stackText());try{return nativeFetch(input,init).finally(release)}catch(error){release();throw error}}) as typeof window.fetch
 const nativeSetInterval=window.setInterval.bind(window),nativeSetTimeout=window.setTimeout.bind(window),nativeClearInterval=window.clearInterval.bind(window),nativeClearTimeout=window.clearTimeout.bind(window)
 const timerOwners=new Map<number,{release:()=>void}>()
 window.setInterval=((callback:TimerHandler,delay?:number,...args:unknown[])=>{if(typeof callback!=='function')return nativeSetInterval(callback,delay,...args);const t=addTask('setInterval',callback,stackText());const id=nativeSetInterval(t.wrapped as TimerHandler,delay,...args);timerOwners.set(id,{release:t.release});return id}) as typeof window.setInterval
 window.setTimeout=((callback:TimerHandler,delay?:number,...args:unknown[])=>{if(typeof callback!=='function')return nativeSetTimeout(callback,delay,...args);let id=0;const t=addTask('setTimeout',callback,stackText(),()=>timerOwners.delete(id));id=nativeSetTimeout(t.wrapped as TimerHandler,delay,...args);timerOwners.set(id,{release:t.release});return id}) as typeof window.setTimeout
 window.clearInterval=((id:number)=>{timerOwners.get(id)?.release();timerOwners.delete(id);nativeClearInterval(id)}) as typeof window.clearInterval
 window.clearTimeout=((id:number)=>{timerOwners.get(id)?.release();timerOwners.delete(id);nativeClearTimeout(id)}) as typeof window.clearTimeout
 const nativeIdle=window.requestIdleCallback?.bind(window),nativeCancelIdle=window.cancelIdleCallback?.bind(window)
 if(nativeIdle){const owners=new Map<number,{release:()=>void}>();window.requestIdleCallback=(callback:IdleRequestCallback,options?:IdleRequestOptions)=>{let id=0;const t=addTask('requestIdleCallback',callback,stackText(),()=>owners.delete(id));id=nativeIdle(t.wrapped as IdleRequestCallback,options);owners.set(id,{release:t.release});return id};if(nativeCancelIdle)window.cancelIdleCallback=(id:number)=>{owners.get(id)?.release();owners.delete(id);nativeCancelIdle(id)}}
 const nativeMicrotask=window.queueMicrotask?.bind(window)
 if(nativeMicrotask)window.queueMicrotask=(callback:VoidFunction)=>{const t=addTask('queueMicrotask',callback,stackText());nativeMicrotask(t.wrapped as VoidFunction)}
 const nativeRAF=window.requestAnimationFrame?.bind(window),nativeCancelRAF=window.cancelAnimationFrame?.bind(window)
 if(nativeRAF){const owners=new Map<number,{release:()=>void}>();window.requestAnimationFrame=(callback:FrameRequestCallback)=>{let id=0;const t=addTask('requestAnimationFrame',callback,stackText(),()=>owners.delete(id));id=nativeRAF(t.wrapped as FrameRequestCallback);owners.set(id,{release:t.release});return id};if(nativeCancelRAF)window.cancelAnimationFrame=(id:number)=>{owners.get(id)?.release();owners.delete(id);nativeCancelRAF(id)}}
 for(const kind of ['MutationObserver','ResizeObserver','IntersectionObserver','PerformanceObserver'] as const){const Native=(window as any)[kind];if(!Native)continue;try{(window as any)[kind]=class extends Native{private __mhlRelease:()=>void;constructor(callback:any){const stack=stackText(),t=addTask(kind,callback,stack);super(t.wrapped);this.__mhlRelease=trackResource(kind,'observer',stack);const original=this.disconnect.bind(this);this.disconnect=()=>{t.release();this.__mhlRelease();original()}}}}catch{}}
 wrapLifecycleConstructor('WebSocket','close','close')
 wrapLifecycleConstructor('Worker','terminate')
 wrapLifecycleConstructor('BroadcastChannel','close')
 wrapLifecycleConstructor('AudioContext','close')
}
install()
export function recordMemoryComponent(name:string,file:string,phase:'mounted'|'unmounted',instanceId:string){if(phase==='mounted'&&location.hash.startsWith('#/memory-trace'))return;const state=window.__mhlTaskTrace;if(!state||state.version!==5)return;const key=instanceId;let item=state.components.get(key);if(!item&&phase==='mounted'){if(state.components.size>=MAX_COMPONENTS){const oldestInactive=[...state.components.entries()].filter(([,v])=>v.active===0).sort((a,b)=>a[1].last_at-b[1].last_at)[0];if(oldestInactive)state.components.delete(oldestInactive[0]);else return}const now=Date.now();item={instance_id:instanceId,name,file,mounted:0,unmounted:0,active:0,created_at:now,last_at:now};state.components.set(key,item)}if(!item)return;if(phase==='mounted'){item.mounted++;item.active++}else{item.unmounted++;item.active=Math.max(0,item.active-1)}item.last_at=Date.now()}
