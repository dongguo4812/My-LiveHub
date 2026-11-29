<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as MemoryInvestigationService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/memoryinvestigationservice.js'

type Snapshot = Awaited<ReturnType<typeof MemoryInvestigationService.GetSnapshot>>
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
  return ({ candidate: '单窗口候选', ambiguous: '多个窗口候选', unmapped: '未映射' } as Record<string, string>)[status] ?? status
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
  return row.window_candidates?.map(item => `${item.window_name} · ${item.hwnd} · ${item.child_class || '未知子窗口类'} (${item.child_hwnd})`).join('\n') || '没有找到所属 PID 匹配的窗口子 HWND'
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
      description="窗口关联使用 Win32 子 HWND 的所属 PID 作为候选证据，不是 WebView2 官方 ProcessInfos 确认结果。单窗口候选、多个窗口候选和未映射会分别显示；不会把候选当成已确认。当前阶段尚未接入页面/frame Heap 和轮询函数归因。"
      type="warning"
      :closable="false"
      show-icon
    />

    <div class="summary-grid">
      <el-card shadow="never" class="metric-card"><span>采集时长</span><strong>{{ formatDuration(snapshot?.duration_seconds) }}</strong><small>采样间隔 2 秒</small></el-card>
      <el-card shadow="never" class="metric-card"><span>WebView2 子进程</span><strong>{{ snapshot?.process_count ?? 0 }}</strong><small>逐 PID 独立记录</small></el-card>
      <el-card shadow="never" class="metric-card"><span>Renderer</span><strong>{{ snapshot?.renderer_count ?? 0 }}</strong><small>由命令行 --type=renderer 识别</small></el-card>
      <el-card shadow="never" class="metric-card"><span>持续增长候选</span><strong>{{ growthCandidates.length }}</strong><small>至少 10 个样本、窗口净增 ≥ 5 MB 且 80% 采样步为正增长</small></el-card>
      <el-card shadow="never" class="metric-card"><span>窗口映射候选</span><strong>{{ snapshot?.mapped_candidate_count ?? 0 }}</strong><small>未映射 {{ snapshot?.unmapped_count ?? 0 }} 个</small></el-card>
    </div>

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
        <el-table-column label="窗口映射" min-width="135"><template #default="{ row }"><el-tag :type="row.mapping_status === 'candidate' ? 'warning' : row.mapping_status === 'ambiguous' ? 'danger' : 'info'" size="small">{{ mappingLabel(row.mapping_status) }}</el-tag></template></el-table-column>
        <el-table-column type="expand">
          <template #default="{ row }">
            <div class="process-detail">
              <div><b>可执行文件</b><span>{{ row.executable }}</span></div>
              <div><b>Working Set（辅助指标）</b><span>{{ formatBytes(row.working_set_bytes) }}</span></div>
              <div><b>进程启动时间</b><span>{{ row.start_time ? new Date(row.start_time).toLocaleString() : '读取失败' }}</span></div>
              <div><b>进程实例键</b><span>{{ row.process_key }}</span></div>
              <div><b>命令行</b><span class="break">{{ row.command_line || row.command_line_error || '未取得' }}</span></div>
              <div><b>窗口候选与原始证据</b><span class="break">{{ mappingCandidates(row) }}</span></div>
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
