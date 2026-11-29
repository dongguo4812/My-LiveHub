<script setup lang="ts">
import {computed,ref,onMounted,onUnmounted} from 'vue'
import {traceState,startMemoryTrace,stopMemoryTrace,exportMemoryTrace,elapsedSeconds} from '../services/memoryOperationTrace'

const tick=ref(0)
let timer:ReturnType<typeof setInterval>|undefined
const timeText=computed(()=>{void tick.value;const n=elapsedSeconds();const h=Math.floor(n/3600),m=Math.floor(n%3600/60),s=n%60;return h>0?String(h).padStart(2,'0')+':'+String(m).padStart(2,'0')+':'+String(s).padStart(2,'0'):String(m).padStart(2,'0')+':'+String(s).padStart(2,'0')})
const bytes=(n:number|null|undefined)=>{if(n==null)return '—';if(!n)return '0 B';const u=['B','KB','MB','GB'];const i=Math.min(Math.floor(Math.log(Math.abs(n))/Math.log(1024)),3);return (n<0?'-':'')+Math.abs(n/1024**i).toFixed(1)+' '+u[i]}
const signed=(n:number|null|undefined)=>n==null?'—':(n>0?'+':'')+bytes(n)
const latest=computed(()=>traceState.samples.at(-1))
const rendererRows=computed(()=> (latest.value?.rendererGrowth||[]).map(g=>{
  const page=(latest.value?.pageAttributions||[]).find(p=>p.renderer_pid===g.pid&&p.mapping_status==='exact-frame')
  return {...g,row_key:String(g.pid),window_name:page?.window_name||'待映射',url:page?.url||'',mapping_status:page?.mapping_status||'unmapped'}
}).sort((a,b)=>Number(b.sustained)-Number(a.sustained)||b.growth_since_start_bytes-a.growth_since_start_bytes))
const growingRendererPids=computed(()=>new Set((latest.value?.rendererGrowth||[]).filter(g=>g.sustained).map(g=>g.pid)))
const candidateRows=computed(()=> (latest.value?.automaticTaskActivity||[]).filter(t=>t.renderer_pid===0||growingRendererPids.value.has(t.renderer_pid)).map(t=>({...t,row_key:[t.target_id,t.kind,t.name,t.schedule_stack].join('|'),window_name:t.window_name,renderer_pid:t.renderer_pid,mapping_status:t.mapping_status})))
const componentRows=computed(()=>(latest.value?.componentActivity||[]).filter(c=>c.renderer_pid===0||growingRendererPids.value.has(c.renderer_pid)).map(c=>({...c,row_key:c.renderer_pid+':'+c.instance_id})))
const resourceRows=computed(()=>(latest.value?.resourceActivity||[]).filter(r=>r.renderer_pid===0||growingRendererPids.value.has(r.renderer_pid)).map(r=>({...r,row_key:[r.renderer_pid,r.kind,r.name,r.source_stack].join('|')})))
const pageMemoryRows=computed(()=>(latest.value?.pageMemory||[]).map(p=>({...p,row_key:p.renderer_pid+':'+p.target_id})))
const allocationRows=computed(()=>(latest.value?.allocationActivity||[]).filter(a=>a.renderer_pid===0||growingRendererPids.value.has(a.renderer_pid)).map((a,i)=>({...a,call_stack_text:(a.call_stack||[]).map(f=>`${f.function_name||'(anonymous)'} (${f.url||''}:${f.line_number||0}:${f.column_number||0})`).join('\n'),row_key:[a.renderer_pid,a.function_name,a.url,a.line_number,i].join('|')})))
const events=computed(()=>[...traceState.operations].reverse().slice(0,50))
onMounted(()=>timer=setInterval(()=>tick.value++,1000))
onUnmounted(()=>{if(timer)clearInterval(timer)})
</script>

<template>
<section class="trace-page">
  <header class="page-heading">
    <div>
      <p class="eyebrow">RENDERER PRIVATE MEMORY TRACE</p>
      <h2>Renderer 私有内存持续增长追踪</h2>
      <p class="muted">每 5 秒独立采样每个 Renderer PID 的 Windows Private Bytes，并把同一 PID 的自动任务执行、创建、清除记录和源码调度栈关联起来。</p>
    </div>
    <el-tag :type="traceState.running?'success':'info'">{{traceState.running?'正在持续监测':traceState.endedAt?'本轮已停止':'尚未开始'}}</el-tag>
  </header>

  <el-card shadow="never">
    <div class="controls">
      <div><span>追踪时长</span><strong>{{timeText}}</strong></div>
      <div><span>采样次数</span><strong>{{traceState.samples.length}}</strong></div>
      <div><span>已记录 UI 操作</span><strong>{{traceState.operations.length}}</strong></div>
      <div><span>丢弃采样 / 操作</span><strong>{{traceState.droppedSampleCount}} / {{traceState.droppedOperationCount+traceState.droppedPendingActionCount}}</strong></div>
      <div class="buttons">
        <el-button data-trace-control type="primary" :disabled="traceState.running" @click="startMemoryTrace">开始持续监测</el-button>
        <el-button data-trace-control :disabled="!traceState.running" @click="stopMemoryTrace">停止监测</el-button>
        <el-button data-trace-control :disabled="!traceState.samples.length" @click="exportMemoryTrace">导出 JSON</el-button>
      </div>
    </div>
    <p v-if="traceState.error" class="error">{{traceState.error}}</p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>逐 Renderer 私有内存状态</strong></template>
    <el-table :data="rendererRows" size="small" max-height="420" row-key="row_key">
      <el-table-column prop="pid" label="Renderer PID" width="115"/>
      <el-table-column prop="window_name" label="所属窗口" width="170"/>
      <el-table-column prop="mapping_status" label="映射状态" width="115"/>
      <el-table-column label="初始 Private Bytes" width="150"><template #default="{row}">{{bytes(row.initial_private_bytes)}}</template></el-table-column>
      <el-table-column label="当前 Private Bytes" width="150"><template #default="{row}">{{bytes(row.private_bytes)}}</template></el-table-column>
      <el-table-column label="较初始增长" width="130"><template #default="{row}">{{signed(row.growth_since_start_bytes)}}</template></el-table-column>
      <el-table-column label="当前增长区间净增" width="150"><template #default="{row}">{{signed(row.net_growth_bytes)}}</template></el-table-column>
      <el-table-column label="最近采样变化" width="130"><template #default="{row}">{{signed(row.delta_bytes)}}</template></el-table-column>
      <el-table-column label="连续增长时长" width="125"><template #default="{row}">{{row.duration_seconds.toFixed(0)}} 秒</template></el-table-column>
      <el-table-column label="连续正增长次数" width="130"><template #default="{row}">{{row.positive_delta_streak}}</template></el-table-column>
      <el-table-column label="判定" width="120"><template #default="{row}"><el-tag :type="row.sustained?'danger':'info'">{{row.sustained?'持续增长':'未达到阈值'}}</el-tag></template></el-table-column>
      <el-table-column prop="url" label="页面 URL" min-width="240" show-overflow-tooltip/>
    </el-table>
    <el-empty v-if="!rendererRows.length" description="等待 Windows Renderer Private Bytes 采样"/>
    <p class="hint">持续增长判定：同一 PID 至少 8 次采样、连续 6 个采样区间 Private Bytes 上升、当前连续增长区间净增至少 32 MiB 且持续至少 30 秒。短暂峰值、持平或回落不会被判定为持续增长。只按 Chromium exact-frame 映射归属页面；映射失败显示“未映射”，不会猜测。</p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>Renderer 页面内存交叉验证</strong></template>
    <el-table :data="pageMemoryRows" size="small" max-height="300" row-key="row_key">
      <el-table-column label="Renderer PID" width="115"><template #default="{row}">{{row.renderer_pid||'待映射'}}</template></el-table-column>
      <el-table-column prop="window_name" label="窗口" width="150"/>
      <el-table-column prop="mapping_status" label="映射状态" width="120"/>
      <el-table-column label="JS Heap Used" width="145"><template #default="{row}">{{bytes(row.js_heap_used_bytes)}}</template></el-table-column>
      <el-table-column prop="dom_nodes" label="DOM 节点" width="110"/>
      <el-table-column prop="dom_event_listeners" label="DOM 事件监听器" width="140"/>
      <el-table-column label="自动埋点" width="110"><template #default="{row}"><el-tag :type="row.instrumentation_ready?'success':'danger'">{{row.instrumentation_ready?'已就绪':'未就绪'}}</el-tag></template></el-table-column>
      <el-table-column label="V8 采样" width="120"><template #default="{row}"><el-tag :type="row.allocation_sampling_captured?'success':row.allocation_sampling_active?'warning':'info'">{{row.allocation_sampling_captured?'已完成':row.allocation_sampling_active?'采集中':'未触发'}}</el-tag></template></el-table-column>
      <el-table-column prop="allocation_sample_count" label="V8 样本数" width="105"/>
      <el-table-column label="V8 分配量" width="120"><template #default="{row}">{{bytes(row.allocation_total_bytes)}}</template></el-table-column>
      <el-table-column prop="automatic_task_count" label="自动任务数" width="105"/>
      <el-table-column prop="component_count" label="Vue 组件数" width="105"/>
      <el-table-column prop="resource_count" label="资源记录数" width="105"/>
      <el-table-column prop="error" label="埋点诊断" min-width="220" show-overflow-tooltip/>
      <el-table-column prop="url" label="页面 URL" min-width="240" show-overflow-tooltip/>
    </el-table>
    <el-empty v-if="!pageMemoryRows.length" description="等待页面内存采样；PID 未映射时仍保留 Target 级数据"/>
    <p class="hint">JS Heap / DOM 与 Windows Private Bytes 分开记录。若 Private Bytes 持续增长而 JS Heap、DOM 稳定，说明增长更可能位于 V8 堆以外的 Chromium / WebView2 原生资源，不能误判为普通 JS 对象泄漏。</p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>增长 Renderer 对应的自动操作（含待映射页面线索）</strong></template>
    <el-table :data="candidateRows" size="small" max-height="420" row-key="row_key">
      <el-table-column label="Renderer PID" width="115"><template #default="{row}">{{row.renderer_pid||'待映射'}}</template></el-table-column>
      <el-table-column prop="mapping_status" label="映射状态" width="120"/>
      <el-table-column prop="window_name" label="窗口" width="150"/>
      <el-table-column prop="kind" label="自动任务类型" width="170"/>
      <el-table-column prop="name" label="回调名称" width="170"/>
      <el-table-column prop="count_delta" label="本区间执行" width="105"/>
      <el-table-column prop="created_delta" label="本区间创建" width="105"/>
      <el-table-column prop="cleared_delta" label="本区间释放" width="105"/>
      <el-table-column prop="active_count" label="当前活动数" width="105"/>
      <el-table-column prop="schedule_stack" label="任务创建源码 / 调用栈" min-width="360" show-overflow-tooltip/>
    </el-table>
    <el-empty v-if="!candidateRows.length" description="等待自动任务采集；未映射页面也会显示 Target 级记录"/>
    <p v-for="(row,index) in latest?.growthTaskCandidates||[]" :key="row.renderer_pid+'-'+index" class="hint">
      PID {{row.renderer_pid}}：{{row.evidence}}；关联 Private Bytes 净增长 {{bytes(row.net_growth_bytes)}}。
    </p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>增长 Renderer 的 V8 分配调用栈</strong></template>
    <el-table :data="allocationRows" size="small" max-height="360" row-key="row_key">
      <el-table-column label="Renderer PID" width="115"><template #default="{row}">{{row.renderer_pid||'待映射'}}</template></el-table-column>
      <el-table-column prop="mapping_status" label="映射状态" width="120"/>
      <el-table-column prop="function_name" label="分配函数" width="180"/>
      <el-table-column label="分配量" width="120"><template #default="{row}">{{bytes(row.allocated_bytes)}}</template></el-table-column>
      <el-table-column prop="url" label="源码 URL" min-width="240" show-overflow-tooltip/>
      <el-table-column label="行 / 列" width="100"><template #default="{row}">{{row.line_number}} / {{row.column_number}}</template></el-table-column>
      <el-table-column prop="call_stack_text" label="调用栈" min-width="360" show-overflow-tooltip/>
    </el-table>
    <el-empty v-if="!allocationRows.length" description="Renderer 达到持续增长阈值后才启动短时 V8 分配采样"/>
    <p class="hint">分配采样每 30 秒进行一次短采样；已持续增长的 Renderer，或 JS Heap / DOM 已显示持续增长的页面均可触发。它定位 JS 分配热点，不等同于证明对象泄漏或原生内存来源。</p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>增长 Renderer 对应的资源生命周期变化</strong></template>
    <el-table :data="resourceRows" size="small" max-height="360" row-key="row_key">
      <el-table-column label="Renderer PID" width="115"><template #default="{row}">{{row.renderer_pid||'待映射'}}</template></el-table-column>
      <el-table-column prop="mapping_status" label="映射状态" width="120"/>
      <el-table-column prop="window_name" label="窗口" width="150"/>
      <el-table-column prop="kind" label="资源类型" width="190"/>
      <el-table-column prop="name" label="资源 / 事件" width="180" show-overflow-tooltip/>
      <el-table-column prop="created_delta" label="本区间创建" width="110"/>
      <el-table-column prop="released_delta" label="本区间释放" width="110"/>
      <el-table-column prop="active_count" label="当前活动数" width="110"/>
      <el-table-column prop="source_stack" label="创建源码 / 调用栈" min-width="360" show-overflow-tooltip/>
    </el-table>
    <el-empty v-if="!resourceRows.length" description="等待资源生命周期基线或后续创建 / 释放变化"/>
    <p class="hint">覆盖事件监听器、定时器回调、Observer、WebSocket、Worker、BroadcastChannel 和 AudioContext。活动数持续增加且释放数不足时，作为资源泄漏候选；仍需结合 Renderer 内存与分配采样判断。</p>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>同一 Renderer 内的 Vue 组件生命周期变化</strong></template>
    <el-table :data="componentRows" size="small" max-height="320" row-key="row_key">
      <el-table-column label="Renderer PID" width="115"><template #default="{row}">{{row.renderer_pid||'待映射'}}</template></el-table-column>
      <el-table-column prop="mapping_status" label="映射状态" width="120"/>
      <el-table-column prop="window_name" label="窗口" width="150"/>
      <el-table-column prop="name" label="组件" width="180"/>
      <el-table-column prop="file" label="源码文件" min-width="280" show-overflow-tooltip/>
      <el-table-column prop="mounted_delta" label="本区间挂载" width="110"/>
      <el-table-column prop="unmounted_delta" label="本区间卸载" width="110"/>
      <el-table-column prop="active" label="当前存活实例" width="120"/>
    </el-table>
    <el-empty v-if="!componentRows.length" description="等待 Vue 组件生命周期基线采集或后续挂载 / 卸载变化"/>
  </el-card>

  <el-card shadow="never">
    <template #header><strong>最近 UI 操作事件（辅助定位触发入口）</strong></template>
    <el-table :data="events" size="small" max-height="300" row-key="id">
      <el-table-column label="时间" width="110"><template #default="{row}">{{new Date(row.at).toLocaleTimeString()}}</template></el-table-column>
      <el-table-column prop="type" label="事件" width="100"/>
      <el-table-column prop="name" label="操作" min-width="180" show-overflow-tooltip/>
      <el-table-column prop="path" label="页面路由" min-width="150" show-overflow-tooltip/>
      <el-table-column prop="selector" label="元素定位" min-width="240" show-overflow-tooltip/>
    </el-table>
  </el-card>
</section>
</template>

<style scoped>
.trace-page{display:flex;flex-direction:column;gap:16px}.page-heading{display:flex;justify-content:space-between;gap:16px}.eyebrow{margin:0 0 8px;color:var(--el-color-primary);font-size:11px;letter-spacing:.14em}.page-heading h2{margin:0;font-size:25px}.muted,.hint{color:var(--el-text-color-secondary);font-size:13px}.controls{display:flex;align-items:center;gap:28px;flex-wrap:wrap}.controls span{display:block;color:var(--el-text-color-secondary);font-size:12px}.controls strong{display:block;margin-top:6px;font-size:22px}.buttons{display:flex;gap:8px;flex-wrap:wrap;margin-left:auto}.hint{margin:14px 0 0}.error{color:var(--el-color-danger)}
</style>
