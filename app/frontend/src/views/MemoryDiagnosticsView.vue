<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as MemoryInvestigationService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/memoryinvestigationservice.js'

type PageSnapshot = {
  page_id: string; window_name: string; window_id?: number; window_hwnd?: string; webview_instance_id?: string; window_mapping_status?: string; window_mapping_error?: string; runtime_kind: string; url: string; route: string; title: string; status: string
  last_seen_at: string; last_sample_at: string; heap_metrics_available: boolean
  js_heap_used_bytes: number; js_heap_total_bytes: number; js_heap_limit_bytes: number
  initial_js_heap_used_bytes: number; js_heap_delta_bytes: number; recent_js_heap_delta_bytes: number
  dom_node_count: number; initial_dom_node_count: number; dom_node_delta: number
  frame_count: number; resource_count: number; frames: { frame_id: string; name: string; title?: string; url: string }[]; frame_metadata_error?: string
}
type OperationSnapshot = {
  operation_id: string; page_id: string; name: string; source: string; operation_type: string
  interval_ms: number; is_scheduled: boolean; execution_count: number; success_count: number; failure_count: number
  active_count: number; max_concurrency: number; request_count: number; request_failure_count: number
  last_duration_ms: number; last_request_duration_ms: number; heap_metrics_available: boolean; last_heap_before_bytes: number; last_heap_after_bytes: number; last_heap_delta_bytes: number; heap_sample_count: number; heap_positive_delta_count: number; heap_delta_total_bytes: number; heap_positive_delta_total_bytes: number; last_error?: string
  last_request_url?: string; last_request_method?: string; last_status_code: number
  last_response_bytes: number; last_response_bytes_known: boolean
}
type Snapshot = Awaited<ReturnType<typeof MemoryInvestigationService.GetSnapshot>> & {
  pages: PageSnapshot[]; operations: OperationSnapshot[]; page_count: number; operation_count: number; operation_events_dropped: number
}
type Process = Snapshot['processes'][number]

const snapshot = ref<Snapshot | null>(null)
const refreshing = ref(false)
const actionLoading = ref(false)
let refreshTimer: ReturnType<typeof setInterval> | undefined

const collecting = computed(() => snapshot.value?.state === 'collecting')
const canStart = computed(() => !snapshot.value || snapshot.value.state === 'idle' || snapshot.value.state === 'stopped')
const paused = computed(() => snapshot.value?.state === 'paused')
const stateLabel = computed(() => ({
  idle: '未开始', collecting: '采集中', paused: '已暂停', stopped: '已停止', error: '采集异常', unavailable: '不可用',
} as Record<string, string>)[snapshot.value?.state ?? 'idle'] ?? '状态未知'))
const stateType = computed(() => snapshot.value?.state === 'collecting' ? 'success' : snapshot.value?.state === 'error' ? 'danger' : 'info')
const growthCandidates = computed(() => snapshot.value?.processes.filter(item => item.trend_status === 'continuous_growth_candidate') ?? [])
const activePages = computed(() => snapshot.value?.pages.filter(item => item.status === 'active') ?? [])
const runningOperations = computed(() => snapshot.value?.operations.filter(item => item.is_scheduled || item.active_count > 0) ?? [])

function formatBytes(value?: number) {
  const bytes = Number(value ?? 0)
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  const index = Math.min(Math.floor(Math.log(Math.abs(bytes)) / Math.log(1024)), units.length - 1)
  return `${(bytes / Math.pow(1024, index)).toFixed(index === 0 ? 0 : 2)} ${units[index]}`
}
function formatSignedBytes(value?: number) {
  const bytes = Number(value ?? 0)
  return `${bytes > 0 ? '+' : ''}${formatBytes(bytes)}`
}
function formatSignedCount(value?: number) {
  const count = Number(value ?? 0)
  return `${count > 0 ? '+' : ''}${count}`
}
function formatFrames(frames?: PageSnapshot['frames']) {
  return frames?.map(frame => [frame.frame_id, frame.name, frame.title ? 'title=' + frame.title : '', frame.url].filter(Boolean).join(' · ')).join(' · ') || '无 iframe'
}
function formatDuration(seconds?: number) {
  let value = Math.max(0, Math.floor(Number(seconds ?? 0)))
  const hours = Math.floor(value / 3600)
  value %= 3600
  const minutes = Math.floor(value / 60)
  const rest = value % 60
  return hours ? `${hours}小时${minutes}分` : minutes ? `${minutes}分${rest}秒` : `${rest}秒`
}
function processTypeLabel(type: string) {
  return ({ browser: 'Browser', renderer: 'Renderer', gpu: 'GPU', utility: 'Utility', crashpad: 'Crashpad', other: '其他子进程', unknown: '未知' } as Record<string, string>)[type] ?? type
}
function mappingLabel(status: string) {
  return ({ confirmed: 'WebView2 已确认', shared: '跨实例共享', candidate: '单窗口候选', ambiguous: '多个窗口候选', unmapped: '未映射' } as Record<string, string>)[status] ?? status
}
function pageMappingLabel(status?: string) {
  return ({ confirmed: '窗口 / 页面唯一对应', candidate: '仅 HWND 窗口候选', shared: '多个页面 / 窗口共享', ambiguous: '页面映射有歧义', unmapped: '未映射', failed: '窗口上下文未取得' } as Record<string, string>)[status ?? ''] ?? status ?? '未映射'
}
function mappingTagType(status: string) {
  return status === 'confirmed' ? 'success' : status === 'shared' || status === 'candidate' ? 'warning' : status === 'ambiguous' ? 'danger' : 'info'
}
function frameMappingLabel(status: string) {
  return ({
    confirmed: 'PID → WebView Frame → 页面 / iframe 已确认',
    ambiguous_page_or_frame_match: '页面 / iframe 匹配存在歧义',
    webview_frame_confirmed_page_unmatched: 'PID → WebView Frame 已确认，页面未匹配',
    webview_frame_id_unavailable: 'WebView FrameID 不可用',
    page_confirmed_frame_id_unavailable: '页面已确认，FrameID 不可用',
    page_confirmed_frame_unmatched: '页面已确认，DOM iframe 未匹配',
    page_confirmed_dom_frame_ambiguous: '页面已确认，但 DOM iframe 匹配歧义',
    ambiguous_page_match: '多个活动页面，无法确定所属页面',
    webview_frame_confirmed: 'WebView Frame 已确认，等待页面匹配',
    window_scoped_candidate: '仅窗口级候选，非精确 Frame 归属',
  } as Record<string, string>)[status] ?? status
}
function mappingFrames(row: Process) {
  return row.associated_frames?.map(frame => [
    'WindowID=' + (frame.window_id ?? '—'),
    'WebView FrameID=' + (frame.webview_frame_id || '—'),
    'Parent=' + (frame.parent_webview_frame_id || '—'),
    frame.kind || 'frame kind unknown',
    frame.name || '(unnamed)',
    frame.url || '(no URL)',
    'Page=' + (frame.page_id || 'unmatched'),
    'Page Frame=' + (frame.frame_id || '—'),
    frameMappingLabel(frame.mapping_status),
  ].join(' · ')).join(String.fromCharCode(10)) || 'WebView2 未返回关联 Frame 信息'
}
function trendLabel(status: string) {
  return ({ continuous_growth_candidate: '持续增长候选', stable_or_fluctuating: '稳定 / 波动', insufficient_data: '样本不足', sample_error: '采样失败', identity_unverified: '进程身份未确认' } as Record<string, string>)[status] ?? '待采样'
}
function trendTagType(status: string) {
  return status === 'continuous_growth_candidate' ? 'danger' : status === 'stable_or_fluctuating' ? 'success' : 'info'
}

async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  try {
    snapshot.value = await MemoryInvestigationService.GetSnapshot()
  } catch (error) {
    ElMessage.error(`读取内存调查状态失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    refreshing.value = false
  }
}
async function startCapture() {
  actionLoading.value = true
  try {
    await MemoryInvestigationService.Start()
    await refresh()
    ElMessage.success('已开始后台内存采集')
  } catch (error) {
    ElMessage.error(`启动采集失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    actionLoading.value = false
  }
}
async function pauseCapture() {
  actionLoading.value = true
  try {
    await MemoryInvestigationService.Pause()
    await refresh()
    ElMessage.success('采集已暂停，当前会话文件保持打开')
  } catch (error) {
    ElMessage.error(`暂停采集失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    actionLoading.value = false
  }
}
async function resumeCapture() {
  actionLoading.value = true
  try {
    await MemoryInvestigationService.Resume()
    await refresh()
    ElMessage.success('已继续后台内存采集')
  } catch (error) {
    ElMessage.error(`继续采集失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    actionLoading.value = false
  }
}
async function stopCapture() {
  actionLoading.value = true
  try {
    await MemoryInvestigationService.Stop()
    await refresh()
    ElMessage.success('采集已停止，JSONL 原始记录已写入')
  } catch (error) {
    ElMessage.error(`停止采集失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    actionLoading.value = false
  }
}
async function sampleNow() {
  actionLoading.value = true
  try {
    await MemoryInvestigationService.SampleNow()
    await refresh()
  } catch (error) {
    ElMessage.error(`立即采样失败：${error instanceof Error ? error.message : String(error)}`)
  } finally {
    actionLoading.value = false
  }
}
function mappingCandidates(row: Process) {
  return row.window_candidates?.map(item => {
    const source = item.webview_instance_id
      ? 'WebView2=' + item.webview_instance_id + ' · WindowID=' + item.window_id + ' · HWND=' + item.hwnd + ' · Kind=' + (item.process_kind || 'unknown') + ' · API=' + (item.mapping_source || 'unknown')
      : '窗口候选=' + item.window_name + ' · HWND=' + item.hwnd + ' · 子窗口类=' + (item.child_class || '未知') + ' (' + (item.child_hwnd || '无') + ')'
    return source + String.fromCharCode(10) + item.evidence
  }).join(String.fromCharCode(10)) || '没有取得 WebView2 官方进程集合或 HWND 候选证据'
}

onMounted(() => {
  void refresh()
  refreshTimer = setInterval(() => void refresh(), 2000)
})
onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
  // 只停止当前页面的 UI 刷新；后台采集由 Go 服务持有，不随页面卸载停止。
})
</script>

<template>
  <section class="memory-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">WEBVIEW2 MEMORY INVESTIGATION</p>
        <h2>内存调查</h2>
        <p class="muted">逐个采集所属 WebView2 子进程的 Private Bytes，保存 PID 生命周期与窗口映射证据。切换页面不会中断后台采集。</p>
      </div>
      <div class="actions">
        <el-tag :type="stateType" effect="dark">{{ stateLabel }}</el-tag>
        <el-button type="primary" :disabled="!canStart || collecting" :loading="actionLoading" @click="startCapture">开始采集</el-button>
        <el-button :disabled="!collecting || actionLoading" @click="sampleNow">立即采样</el-button>
        <el-button :disabled="!collecting || actionLoading" @click="pauseCapture">暂停采集</el-button>
        <el-button :disabled="!paused || actionLoading" @click="resumeCapture">继续采集</el-button>
        <el-button type="danger" plain :disabled="!collecting && !paused && snapshot?.state !== 'error'" :loading="actionLoading" @click="stopCapture">停止采集</el-button>
      </div>
    </header>

    <el-alert
      title="当前映射状态说明"
      description="窗口关联目前仍是 Win32 子 HWND 的候选证据，尚非 WebView2 官方 ProcessInfos 确认。页面 Heap / DOM 与操作追踪已覆盖工作台主窗口各路由及场景渲染页；主窗口会自动登记间隔 ≥250 ms 的 setInterval 回调并记录调用位置。Private Bytes 仍是进程级数据，不能直接分摊给页面或操作。"
      type="warning"
      :closable="false"
      show-icon
    />

    <div class="summary-grid">
      <el-card shadow="never" class="metric-card"><span>采集时长</span><strong>{{ formatDuration(snapshot?.duration_seconds) }}</strong><small>采样间隔 2 秒</small></el-card>
      <el-card shadow="never" class="metric-card"><span>WebView2 子进程</span><strong>{{ snapshot?.process_count ?? 0 }}</strong><small>逐 PID 独立记录</small></el-card>
      <el-card shadow="never" class="metric-card"><span>Renderer</span><strong>{{ snapshot?.renderer_count ?? 0 }}</strong><small>由命令行 --type=renderer 识别</small></el-card>
      <el-card shadow="never" class="metric-card"><span>持续增长候选</span><strong>{{ growthCandidates.length }}</strong><small>至少 10 个样本、窗口净增 ≥ 5 MB 且 80% 采样步为正增长</small></el-card>
      <el-card shadow="never" class="metric-card"><span>窗口映射已确认</span><strong>{{ snapshot?.confirmed_mapping_count ?? 0 }}</strong><small>候选 {{ snapshot?.mapped_candidate_count ?? 0 }} · 共享 {{ snapshot?.shared_mapping_count ?? 0 }} · 未映射 {{ snapshot?.unmapped_count ?? 0 }}</small></el-card>
    </div>

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>页面 / Frame 内存采样</strong>
          <span class="muted">当前活动页面 {{ activePages.length }} · 已登记页面 {{ snapshot?.page_count ?? 0 }}</span>
        </div>
      </template>
      <el-table :data="snapshot?.pages ?? []" size="small" row-key="page_id" empty-text="尚无页面上报；打开场景渲染页后会自动登记">
        <el-table-column prop="window_name" label="窗口" width="125" />
        <el-table-column prop="title" label="页面标题" min-width="150" />
        <el-table-column prop="route" label="路由" min-width="150" />
        <el-table-column label="JS Heap 当前 / 增长" min-width="170"><template #default="{ row }">{{ row.heap_metrics_available ? formatBytes(row.js_heap_used_bytes) + ' / ' + formatSignedBytes(row.js_heap_delta_bytes) : '浏览器未提供 Heap 指标' }}</template></el-table-column>
        <el-table-column label="最近 Heap 变化" min-width="130"><template #default="{ row }">{{ row.heap_metrics_available ? formatSignedBytes(row.recent_js_heap_delta_bytes) : '—' }}</template></el-table-column>
        <el-table-column label="DOM 节点 / 增长" min-width="135"><template #default="{ row }">{{ row.dom_node_count }} / {{ formatSignedCount(row.dom_node_delta) }}</template></el-table-column>
        <el-table-column label="iframe / 资源" width="115"><template #default="{ row }">{{ row.frame_count }} / {{ row.resource_count }}</template></el-table-column>
        <el-table-column prop="status" label="页面状态" width="100" />
        <el-table-column type="expand"><template #default="{ row }"><div class="process-detail"><div><b>Page Instance ID</b><span>{{ row.page_id }}</span></div><div><b>Wails Window / WebView 实例</b><span>{{ row.window_name || '未知窗口' }} · WindowID={{ row.window_id ?? '—' }} · HWND={{ row.window_hwnd || '—' }} · {{ row.webview_instance_id || '未登记' }} · {{ pageMappingLabel(row.window_mapping_status) }}{{ row.window_mapping_error ? ' · ' + row.window_mapping_error : '' }}</span></div><div><b>完整 URL</b><span class="break">{{ row.url }}</span></div><div><b>JS Heap 初始值 / 总量 / 上限</b><span>{{ formatBytes(row.initial_js_heap_used_bytes) }} / {{ formatBytes(row.js_heap_total_bytes) }} / {{ formatBytes(row.js_heap_limit_bytes) }}</span></div><div><b>Frame 元数据</b><span class="break">{{ row.frame_metadata_error || formatFrames(row.frames) }}</span></div></div></template></el-table-column>
      </el-table>
      <p class="hint">JS Heap 取自 Chromium performance.memory（若当前 WebView2 未暴露则标记不可用）；DOM、iframe、资源数量是页面级指标。当前逐页接入范围为场景渲染页。</p>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>轮询 / 请求操作追踪</strong>
          <span class="muted">运行中 {{ runningOperations.length }} · 事件丢弃 {{ snapshot?.operation_events_dropped ?? 0 }}</span>
        </div>
      </template>
      <el-table :data="snapshot?.operations ?? []" size="small" row-key="operation_id" empty-text="尚无操作登记">
        <el-table-column prop="name" label="操作名称" min-width="190" />
        <el-table-column prop="source" label="源码位置" min-width="210" />
        <el-table-column label="周期" width="90"><template #default="{ row }">{{ row.interval_ms ? row.interval_ms + ' ms' : row.operation_type }}</template></el-table-column>
        <el-table-column label="执行成功 / 失败" width="130"><template #default="{ row }">{{ row.success_count }} / {{ row.failure_count }}</template></el-table-column>
        <el-table-column label="当前 / 最大并发" width="125"><template #default="{ row }">{{ row.active_count }} / {{ row.max_concurrency }}</template></el-table-column>
        <el-table-column label="请求成功 / 失败" width="130"><template #default="{ row }">{{ row.request_count - row.request_failure_count }} / {{ row.request_failure_count }}</template></el-table-column>
        <el-table-column label="最近耗时" width="100"><template #default="{ row }">{{ row.last_duration_ms }} ms</template></el-table-column>
        <el-table-column label="执行前后 Heap 变化" min-width="160"><template #default="{ row }">{{ row.heap_metrics_available ? formatBytes(row.last_heap_before_bytes) + ' → ' + formatBytes(row.last_heap_after_bytes) + ' (' + formatSignedBytes(row.last_heap_delta_bytes) + ')' : '不可用' }}</template></el-table-column>
        <el-table-column label="Heap 正增长执行次数" width="145"><template #default="{ row }">{{ row.heap_positive_delta_count }} / {{ row.heap_sample_count }}</template></el-table-column>
        <el-table-column label="累计 Heap 净变化" width="125"><template #default="{ row }">{{ formatSignedBytes(row.heap_delta_total_bytes) }}</template></el-table-column>
        <el-table-column label="调度状态" width="95"><template #default="{ row }">{{ row.is_scheduled ? '运行中' : '未调度' }}</template></el-table-column>
        <el-table-column type="expand"><template #default="{ row }"><div class="process-detail"><div><b>Operation ID</b><span>{{ row.operation_id }}</span></div><div><b>所属 Page ID</b><span>{{ row.page_id }}</span></div><div><b>最近请求</b><span class="break">{{ row.last_request_method }} {{ row.last_request_url || '—' }}</span></div><div><b>HTTP 状态 / 响应大小</b><span>{{ row.last_status_code || '—' }} / {{ row.last_response_bytes_known ? formatBytes(row.last_response_bytes) : '响应大小未知' }}</span></div><div><b>最近请求耗时</b><span>{{ row.last_request_duration_ms }} ms</span></div><div><b>累计正 Heap 增长</b><span>{{ formatSignedBytes(row.heap_positive_delta_total_bytes) }}</span></div><div v-if="row.last_error"><b>最近错误 / 卸载异常</b><span class="error-text">{{ row.last_error }}</span></div></div></template></el-table-column>
      </el-table>
      <p class="hint">工作台页面会自动追踪间隔 ≥250 ms 的 setInterval 回调及其源码调用栈；场景渲染页另有明确命名的场景、音乐、队列、Live2D、嘴型同步、LOL Hex 健康检查、歌词与事件补载操作。请求响应大小仅在服务端提供 Content-Length 时标记为已知；跨越 await 后才发起的请求需要拆分子操作。操作时间相关性不等于已证明因果。</p>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>WebView2 / Renderer 逐进程内存</strong>
          <span class="muted">最近采样：{{ snapshot?.last_sample_at ? new Date(snapshot.last_sample_at).toLocaleTimeString() : '—' }} · 样本 {{ snapshot?.sample_count ?? 0 }}</span>
        </div>
      </template>
      <el-table :data="snapshot?.processes ?? []" size="small" row-key="process_key" empty-text="尚未发现所属 WebView2 子进程；开始采集后会自动刷新">
        <el-table-column prop="pid" label="PID" width="82" />
        <el-table-column label="进程类型" width="105"><template #default="{ row }">{{ processTypeLabel(row.process_type) }}</template></el-table-column>
        <el-table-column prop="parent_pid" label="父 PID" width="82" />
        <el-table-column label="初始 Private Bytes" min-width="135"><template #default="{ row }">{{ formatBytes(row.initial_private_bytes) }}</template></el-table-column>
        <el-table-column label="当前 Private Bytes" min-width="135"><template #default="{ row }">{{ formatBytes(row.private_bytes) }}</template></el-table-column>
        <el-table-column label="较初始增长" min-width="120"><template #default="{ row }">{{ formatSignedBytes(row.private_delta_bytes) }}</template></el-table-column>
        <el-table-column label="最近采样变化" min-width="120"><template #default="{ row }">{{ formatSignedBytes(row.recent_delta_bytes) }}</template></el-table-column>
        <el-table-column label="连续正增长次数" width="112"><template #default="{ row }">{{ row.positive_growth_samples }}</template></el-table-column>
        <el-table-column label="连续增长时长" width="115"><template #default="{ row }">{{ formatDuration(row.growth_duration_seconds) }}</template></el-table-column>
        <el-table-column label="增长速率 MB/min" width="120"><template #default="{ row }">{{ row.growth_rate_mb_per_minute.toFixed(2) }}</template></el-table-column>
        <el-table-column label="趋势判定" min-width="135"><template #default="{ row }"><el-tag :type="trendTagType(row.trend_status)" size="small">{{ trendLabel(row.trend_status) }}</el-tag></template></el-table-column>
        <el-table-column label="窗口映射" min-width="145"><template #default="{ row }"><el-tag :type="mappingTagType(row.mapping_status)" size="small">{{ mappingLabel(row.mapping_status) }}</el-tag></template></el-table-column>
        <el-table-column type="expand">
          <template #default="{ row }">
            <div class="process-detail">
              <div><b>可执行文件</b><span>{{ row.executable }}</span></div>
              <div><b>Working Set（辅助指标）</b><span>{{ formatBytes(row.working_set_bytes) }}</span></div>
              <div><b>进程启动时间</b><span>{{ row.start_time ? new Date(row.start_time).toLocaleString() : '读取失败' }}</span></div>
              <div><b>进程实例键</b><span>{{ row.process_key }}</span></div>
              <div><b>命令行</b><span class="break">{{ row.command_line || row.command_line_error || '未取得' }}</span></div>
              <div><b>WebView2 实例 / 窗口证据</b><span class="break">{{ mappingCandidates(row) }}</span></div><div><b>Renderer → WebView2 Frame → 页面 / iframe</b><span class="break">{{ mappingFrames(row) }}</span></div><div v-if="row.mapping_error"><b>映射接口状态</b><span class="break error-text">{{ row.mapping_error }}</span></div><div><b>关联页面实例</b><span class="break">{{ row.associated_page_ids?.join('、') || '暂无关联页面' }} · {{ pageMappingLabel(row.associated_page_mapping_status) }}</span></div>
              <div v-if="row.memory_error"><b>Private Bytes 采集错误</b><span class="error-text">{{ row.memory_error }}</span></div>
              <div v-if="row.image_path_error"><b>映像路径读取错误</b><span class="error-text">{{ row.image_path_error }}</span></div>
              <div v-if="row.start_time_error"><b>启动时间读取错误</b><span class="error-text">{{ row.start_time_error }}</span></div>
              <div><b>增长窗口</b><span>{{ row.growth_window_samples }} 个样本 · 净变化 {{ formatSignedBytes(row.growth_window_delta_bytes) }} · 连续增长 {{ formatDuration(row.growth_duration_seconds) }}</span></div>
            </div>
          </template>
        </el-table-column>
      </el-table>
      <p class="hint">Private Bytes 是进程级数据，不会直接分摊给某个页面或轮询。趋势候选仅表示采样窗口内持续上升，不能单独作为泄漏结论。</p>
    </el-card>

    <el-card shadow="never" class="file-card">
      <template #header><strong>调查会话与原始数据</strong></template>
      <div class="file-grid">
        <div><span>会话 ID</span><strong>{{ snapshot?.session_id || '—' }}</strong></div>
        <div><span>开始时间</span><strong>{{ snapshot?.started_at ? new Date(snapshot.started_at).toLocaleString() : '—' }}</strong></div>
        <div><span>采集文件大小</span><strong>{{ formatBytes(snapshot?.output_bytes) }}</strong></div>
        <div><span>采集文件路径</span><strong class="break">{{ snapshot?.output_path || '开始采集后生成' }}</strong></div>
      </div>
      <el-alert v-if="snapshot?.last_error" :title="snapshot.last_error" type="error" :closable="false" show-icon />
    </el-card>
  </section>
</template>

<style scoped>
.memory-page{display:flex;flex-direction:column;gap:18px}
.page-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:20px}
.page-heading h2{margin:0 0 7px;font-size:24px}
.eyebrow{margin:0 0 8px;color:var(--app-accent);font-size:11px;font-weight:700;letter-spacing:1.5px}
.muted,.hint{color:var(--el-text-color-secondary);font-size:12px}
.actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.summary-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:12px}
.metric-card{display:flex;flex-direction:column;gap:8px}
.metric-card span,.file-grid span{color:var(--el-text-color-secondary);font-size:12px}
.metric-card strong{font-size:24px;font-weight:650}
.metric-card small{color:var(--el-text-color-secondary);font-size:11px}
.card-heading{display:flex;justify-content:space-between;align-items:center;gap:12px}
.process-detail{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px 24px;padding:12px 24px}
.process-detail>div{display:flex;flex-direction:column;gap:5px;min-width:0}
.process-detail b{font-size:12px;color:var(--el-text-color-secondary)}
.process-detail span{font-size:12px;overflow-wrap:anywhere}
.break{white-space:pre-wrap;overflow-wrap:anywhere}
.file-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}
.file-grid>div{display:flex;flex-direction:column;gap:6px;min-width:0}
.file-grid strong{font-size:13px;font-weight:500;overflow-wrap:anywhere}
.hint{margin:12px 0 0}
.error-text{color:var(--el-color-danger)}
@media(max-width:900px){.page-heading{flex-direction:column}.process-detail,.file-grid{grid-template-columns:1fr}}
</style>
