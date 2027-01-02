<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { Events } from '@wailsio/runtime'
import * as MonitorService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'
import * as GameServicesMonitorService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/gameservicesmonitorservice.js'

type Metrics = Awaited<ReturnType<typeof MonitorService.GetSystemMetrics>>
type GameServicesSnapshot = Awaited<ReturnType<typeof GameServicesMonitorService.GetSnapshot>>

const metrics = ref<Metrics | null>(null)
const gameServices = ref<GameServicesSnapshot | null>(null)
const errors = ref<Record<string, string>>({})
const refreshing = ref(false)
const lastUpdated = ref<Date | null>(null)
let unsubscribers: Array<() => void> = []

const formatBytes = (value?: number) => {
  const n = Number(value ?? 0)
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.min(Math.floor(Math.log(n) / Math.log(1024)), units.length - 1)
  return `${(n / Math.pow(1024, index)).toFixed(index === 0 ? 0 : 1)} ${units[index]}`
}
const formatDuration = (seconds?: number) => {
  let value = Math.max(0, Math.floor(Number(seconds ?? 0)))
  const days = Math.floor(value / 86400); value %= 86400
  const hours = Math.floor(value / 3600); value %= 3600
  const minutes = Math.floor(value / 60); const rest = value % 60
  const time = hours ? `${hours}小时${minutes}分` : minutes ? `${minutes}分${rest}秒` : `${rest}秒`
  return days ? `${days}天${time}` : time
}
const consumerLabels = (consumers: unknown[] | undefined) => (consumers ?? []).map((consumer) => {
  const name = String(consumer)
  return name === 'hex' ? 'LOL Hex' : name === 'tft' ? '云顶之弈' : name
}).join('、') || '无'

async function refreshAll() {
  if (refreshing.value) return
  refreshing.value = true
  const tasks = [
    ['系统资源', async () => { metrics.value = await MonitorService.GetSystemMetrics() }],
    ['游戏共享服务', async () => { gameServices.value = await GameServicesMonitorService.GetSnapshot() }],
  ] as const
  const results = await Promise.allSettled(tasks.map(([, run]) => run()))
  const nextErrors: Record<string, string> = {}
  results.forEach((result, index) => {
    if (result.status === 'rejected') nextErrors[tasks[index][0]] = result.reason instanceof Error ? result.reason.message : String(result.reason)
  })
  errors.value = nextErrors
  lastUpdated.value = new Date()
  refreshing.value = false
}

onMounted(() => {
  unsubscribers = [
    Events.On('monitor:metrics', event => { metrics.value = event.data as Metrics; lastUpdated.value = new Date() }),
    Events.On('monitor:game-services', event => { gameServices.value = event.data as GameServicesSnapshot; lastUpdated.value = new Date() }),
  ]
  void refreshAll()
})
onUnmounted(() => {
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <section class="monitor-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">LIVE SYSTEM OBSERVABILITY</p>
        <h2>实时监控</h2>
        <p class="muted">仅展示游戏共享服务、系统资源与运行时间，以及 My-LiveHub 进程组内存明细。</p>
      </div>
      <div class="refresh-meta">
        <span>状态变化原生推送；系统资源与共享服务每 10 秒采样一次</span>
        <span>最近更新：{{ lastUpdated?.toLocaleTimeString() ?? '—' }}</span>
        <el-button :loading="refreshing" @click="refreshAll">立即刷新</el-button>
      </div>
    </header>

    <el-alert v-for="(message, name) in errors" :key="name" :title="`${name}读取失败：${message}`" type="warning" :closable="false" show-icon />

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>LOL Hex / TFT 共享服务</strong>
          <el-tag size="small" effect="plain">{{ gameServices?.shared_services?.filter(item => item.running).length ?? 0 }} / {{ gameServices?.shared_services?.length ?? 0 }} 项运行中</el-tag>
        </div>
      </template>
      <el-table :data="gameServices?.shared_services ?? []" size="small" row-key="name" empty-text="暂无共享服务数据">
        <el-table-column prop="name" label="共享服务" width="120" />
        <el-table-column label="运行状态" width="110">
          <template #default="{ row }"><el-tag :type="row.running ? 'success' : 'info'" size="small">{{ row.running ? '运行中' : '已停止' }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="consumer_count" label="使用模块数" width="105" />
        <el-table-column label="当前使用模块" min-width="150">
          <template #default="{ row }">{{ consumerLabels(row.consumers) }}</template>
        </el-table-column>
        <el-table-column prop="start_count" label="累计启动" width="95" />
        <el-table-column prop="stop_count" label="累计停止" width="95" />
        <el-table-column label="Worker PID" width="105">
          <template #default="{ row }">{{ row.name === 'OCR' ? (gameServices?.ocr?.pid || '—') : '—' }}</template>
        </el-table-column>
      </el-table>
      <div class="shared-health-grid">
        <div><span>LCU 客户端连接</span><strong><el-tag :type="gameServices?.lcu?.available ? 'success' : 'info'" size="small">{{ gameServices?.lcu?.available ? '已连接' : '未连接' }}</el-tag></strong><small>{{ gameServices?.lcu?.message ?? '读取中' }}</small></div>
        <div><span>OCR Worker</span><strong><el-tag :type="gameServices?.ocr?.running ? 'success' : 'info'" size="small">{{ gameServices?.ocr?.running ? '运行中' : '已停止' }}</el-tag></strong><small>PID：{{ gameServices?.ocr?.pid || '—' }}</small></div>
      </div>
      <p class="hint">数据直接读取共享生命周期管理器及 LCU/OCR 服务状态；页面只读，不会启动或停止服务。启动次数和停止次数按成功的共享服务生命周期操作累计。</p>
    </el-card>

    <el-card shadow="never">
      <template #header><div class="card-heading"><strong>系统资源与运行时间</strong><el-tag size="small" effect="plain">Windows 进程与 Go 运行时</el-tag></div></template>
      <div class="system-grid">
        <div><span>整个 My-LiveHub 进程组工作集</span><strong>{{ formatBytes(metrics?.application_working_set_bytes) }}</strong></div>
        <div><span>整个 My-LiveHub 进程组私有内存</span><strong>{{ formatBytes(metrics?.application_private_bytes) }}</strong></div>
        <div><span>整个应用进程数量</span><strong>{{ metrics?.application_process_count ?? '—' }} 个</strong></div>
        <div><span>程序运行时间</span><strong>{{ formatDuration(metrics?.uptime_seconds) }}</strong></div>
        <div><span>系统 CPU 占用</span><strong>{{ metrics ? metrics.system_cpu_percent.toFixed(1) + '%' : '—' }}</strong></div>
        <div><span>My-LiveHub 进程 CPU 占用</span><strong>{{ metrics ? metrics.process_cpu_percent.toFixed(1) + '%' : '—' }}</strong></div>
        <div><span>My-LiveHub 工作集（实际物理内存）</span><strong>{{ formatBytes(metrics?.process_working_set_bytes) }}</strong></div>
        <div><span>主进程工作集峰值</span><strong>{{ formatBytes(metrics?.process_working_set_peak_bytes) }}</strong></div>
        <div><span>My-LiveHub 私有内存</span><strong>{{ formatBytes(metrics?.process_private_bytes) }}</strong></div>
        <div><span>主进程私有内存峰值</span><strong>{{ formatBytes(metrics?.process_private_peak_bytes) }}</strong></div>
        <div><span>主进程工作集较基线变化</span><strong>{{ metrics?.memory_baseline_ready ? (metrics.process_working_set_delta_bytes >= 0 ? '+' : '') + formatBytes(Math.abs(metrics.process_working_set_delta_bytes)) : '采样中' }}</strong></div>
        <div><span>主进程私有内存较基线变化</span><strong>{{ metrics?.memory_baseline_ready ? (metrics.process_private_delta_bytes >= 0 ? '+' : '') + formatBytes(Math.abs(metrics.process_private_delta_bytes)) : '采样中' }}</strong></div>
        <div><span>所属 WebView2 子进程</span><strong>{{ metrics?.webview2_process_count ?? '—' }} 个</strong></div>
        <div><span>所属 WebView2 工作集合计</span><strong>{{ formatBytes(metrics?.webview2_working_set_bytes) }}</strong></div>
        <div><span>WebView2 工作集峰值</span><strong>{{ formatBytes(metrics?.webview2_working_set_peak_bytes) }}</strong></div>
        <div><span>WebView2 私有内存峰值</span><strong>{{ formatBytes(metrics?.webview2_private_peak_bytes) }}</strong></div>
        <div><span>WebView2 工作集较基线变化</span><strong>{{ metrics?.memory_baseline_ready ? (metrics.webview2_working_set_delta_bytes >= 0 ? '+' : '') + formatBytes(Math.abs(metrics.webview2_working_set_delta_bytes)) : '采样中' }}</strong></div>
        <div><span>WebView2 私有内存较基线变化</span><strong>{{ metrics?.memory_baseline_ready ? (metrics.webview2_private_delta_bytes >= 0 ? '+' : '') + formatBytes(Math.abs(metrics.webview2_private_delta_bytes)) : '采样中' }}</strong></div>
        <div><span>Go 堆内存使用</span><strong>{{ formatBytes(metrics?.go_heap_alloc_bytes) }}</strong></div>
        <div><span>Go 堆内存保留</span><strong>{{ formatBytes(metrics?.go_heap_sys_bytes) }}</strong></div>
        <div><span>累计内存分配</span><strong>{{ formatBytes(metrics?.go_total_alloc_bytes) }}</strong></div>
        <div><span>运行中的 Goroutine</span><strong>{{ metrics?.goroutines ?? '—' }}</strong></div>
        <div><span>逻辑 CPU 数</span><strong>{{ metrics?.cpu_count ?? '—' }}</strong></div>
        <div><span>内存采样次数</span><strong>{{ metrics?.memory_sample_count ?? 0 }}</strong></div>
      </div>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>My-LiveHub 进程组内存明细</strong>
          <el-tag size="small" effect="plain">{{ metrics?.application_processes?.length ?? 0 }} 个进程</el-tag>
        </div>
      </template>
      <el-table :data="metrics?.application_processes ?? []" size="small" row-key="process_id" empty-text="暂无进程内存数据" max-height="420">
        <el-table-column prop="process_id" label="PID" width="95" />
        <el-table-column prop="parent_process_id" label="父 PID" width="95" />
        <el-table-column prop="name" label="进程" min-width="190" show-overflow-tooltip />
        <el-table-column label="工作集" width="125" align="right"><template #default="{ row }">{{ formatBytes(row.working_set_bytes) }}</template></el-table-column>
        <el-table-column label="私有内存" width="125" align="right"><template #default="{ row }">{{ formatBytes(row.private_bytes) }}</template></el-table-column>
      </el-table>
      <p class="hint">总量为主进程与当前可识别的全部子孙进程之和；进程树之外、无法确认归属的进程不会计入，避免把其他软件的 WebView2 算进来。</p>
    </el-card>
  </section>
</template>

<style scoped>
.monitor-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:20px}.eyebrow{margin:0 0 8px;color:var(--el-color-primary);font-size:11px;letter-spacing:.15em}.page-heading h2{margin:0;font-size:25px}.muted,.hint{color:var(--el-text-color-secondary);font-size:13px}.muted{margin:8px 0 0}.refresh-meta{display:flex;align-items:flex-end;flex-direction:column;gap:7px;color:var(--el-text-color-secondary);font-size:12px}.card-heading{display:flex;align-items:center;justify-content:space-between}.shared-health-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:18px;margin-top:16px}.shared-health-grid span,.shared-health-grid small{display:block;color:var(--el-text-color-secondary);font-size:12px}.shared-health-grid strong{display:block;margin:7px 0}.system-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:18px}.system-grid span{display:block;color:var(--el-text-color-secondary);font-size:12px}.system-grid strong{display:block;margin-top:7px;font-size:18px;font-variant-numeric:tabular-nums}.hint{margin:16px 0 0;font-size:12px}.refresh-meta span{white-space:nowrap}
@media(max-width:1100px){.system-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:700px){.page-heading{flex-direction:column}.refresh-meta{align-items:flex-start}.system-grid{grid-template-columns:1fr 1fr}}
</style>
