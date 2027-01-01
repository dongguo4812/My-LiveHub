<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Events } from '@wailsio/runtime'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import * as PlatformService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/platformservice.js'
import * as MusicService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/musicservice.js'
import * as VideoQueueService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/videoqueueservice.js'
import * as MonitorService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'
import * as GameServicesMonitorService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/gameservicesmonitorservice.js'

type CoreStatus = Awaited<ReturnType<typeof CoreService.GetStatus>>
type ModuleStatus = Awaited<ReturnType<typeof CoreService.GetModules>>[number]
type PlatformStatus = Awaited<ReturnType<typeof PlatformService.GetPlatforms>>[number]
type LiveEvent = Awaited<ReturnType<typeof PlatformService.GetEvents>>[number]
type MusicQueue = Awaited<ReturnType<typeof MusicService.GetQueue>>
type MusicPlayback = Awaited<ReturnType<typeof MusicService.GetPlaybackStatus>>
type VideoSnapshot = Awaited<ReturnType<typeof VideoQueueService.GetSnapshot>>
type Metrics = Awaited<ReturnType<typeof MonitorService.GetSystemMetrics>>
type WebView2Instance = Awaited<ReturnType<typeof MonitorService.GetWebView2Instances>>[number]
type GameServicesSnapshot = Awaited<ReturnType<typeof GameServicesMonitorService.GetSnapshot>>

const core = ref<CoreStatus | null>(null)
const modules = ref<ModuleStatus[]>([])
const platforms = ref<PlatformStatus[]>([])
const events = ref<LiveEvent[]>([])
const musicQueue = ref<MusicQueue | null>(null)
const musicPlayback = ref<MusicPlayback | null>(null)
const video = ref<VideoSnapshot | null>(null)
const metrics = ref<Metrics | null>(null)
const webView2Instances = ref<WebView2Instance[]>([])
const gameServices = ref<GameServicesSnapshot | null>(null)
const errors = ref<Record<string, string>>({})
const refreshing = ref(false)
const lastUpdated = ref<Date | null>(null)
let unsubscribers: Array<() => void> = []
let onCoreStatus: ((event: Event) => void) | undefined
let onMusicSnapshot: ((event: Event) => void) | undefined

const connectedPlatforms = computed(() => platforms.value.filter(item => item.status === 'connected').length)
const runningModules = computed(() => modules.value.filter(item => item.status === 'running').length)
const failedModules = computed(() => modules.value.filter(item => item.status === 'failed').length)
const eventCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const item of events.value) counts[item.type] = (counts[item.type] ?? 0) + 1
  return counts
})
const currentTrack = computed(() => musicPlayback.value?.track ?? musicQueue.value?.current?.track ?? null)
const musicState = computed(() => musicPlayback.value?.state ?? 'unavailable')
const videoState = computed(() => {
  if (!video.value?.current) return '空闲'
  if (video.value.playback?.is_playing) return '正在播放'
  if (video.value.playback?.is_paused) return '已暂停'
  if (video.value.playback?.is_open) return '播放器已打开'
  return '正在准备'
})
const coreStatusText = computed(() => {
  const map: Record<string, string> = { created: '待启动', starting: '启动中', running: '运行中', stopping: '停止中', stopped: '已停止', failed: '启动失败' }
  return core.value ? map[core.value.status] ?? core.value.status : '读取中'
})
const formatMB = (value?: number) => (Number(value ?? 0) / (1024 * 1024)).toFixed(1)\nconst formatBytes = (value?: number) => {
  const n = Number(value ?? 0)
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  const index = Math.min(Math.floor(Math.log(n) / Math.log(1024)), units.length - 1)
  return `${(n / Math.pow(1024, index)).toFixed(index === 0 ? 0 : 1)} ${units[index]}`
}
const formatDuration = (seconds?: number) => {
  let value = Math.max(0, Math.floor(Number(seconds ?? 0)))
  const hours = Math.floor(value / 3600); value %= 3600
  const minutes = Math.floor(value / 60); const rest = value % 60
  return hours ? `${hours}小时${minutes}分` : minutes ? `${minutes}分${rest}秒` : `${rest}秒`
}
const moduleLabel = (id: string) => ({ 'platform-connections': '直播平台连接', voice: '语音播报', music: '音乐播放', video: '视频点播', live2d: 'Live2D', 'lol-hex-display': 'LOL Hex', tft: '云顶之弈' } as Record<string, string>)[id] ?? id
const statusType = (status: string) => status === 'running' || status === 'connected' ? 'success' : status === 'failed' ? 'danger' : status === 'starting' || status === 'connecting' ? 'warning' : 'info'
const consumerLabels = (consumers: unknown[] | undefined) => (consumers ?? []).map((consumer) => {
  const name = String(consumer)
  return name === 'hex' ? 'LOL Hex' : name === 'tft' ? '云顶之弈' : name
}).join('、') || '无'

async function refreshAll() {
  if (refreshing.value) return
  refreshing.value = true
  const tasks = [
    ['核心服务', async () => { core.value = await CoreService.GetStatus(); modules.value = await CoreService.GetModules() }],
    ['平台连接', async () => { platforms.value = await PlatformService.GetPlatforms() }],
    ['事件流', async () => { events.value = await PlatformService.GetEvents() }],
    ['音乐播放', async () => { musicQueue.value = await MusicService.GetQueue(); try { musicPlayback.value = await MusicService.GetPlaybackStatus() } catch { musicPlayback.value = null } }],
    ['视频点播', async () => { video.value = await VideoQueueService.GetSnapshot() }],
    ['系统资源', async () => { metrics.value = await MonitorService.GetSystemMetrics() }],
    ['WebView2 实例', async () => { webView2Instances.value = await MonitorService.GetWebView2Instances() }],
    ['游戏共享服务', async () => { gameServices.value = await GameServicesMonitorService.GetSnapshot() }],
  ] as const
  const results = await Promise.allSettled(tasks.map(([, run]) => run()))
  const nextErrors: Record<string, string> = {}
  results.forEach((result, index) => { if (result.status === 'rejected') nextErrors[tasks[index][0]] = result.reason instanceof Error ? result.reason.message : String(result.reason) })
  errors.value = nextErrors
  lastUpdated.value = new Date()
  refreshing.value = false
}
onMounted(() => {
  onCoreStatus = (event: Event) => {
    const value = (event as CustomEvent<{ status: CoreStatus; modules: ModuleStatus[] }>).detail
    core.value = value.status
    modules.value = value.modules
  }
  onMusicSnapshot = (event: Event) => {
    const value = (event as CustomEvent<{ queue: MusicQueue; playback: MusicPlayback }>).detail
    musicQueue.value = value.queue
    musicPlayback.value = value.playback
  }
  window.addEventListener('mylivehub:core-status', onCoreStatus)
  window.addEventListener('mylivehub:music-view-snapshot', onMusicSnapshot)
  unsubscribers = [
    Events.On('platform:status', event => { platforms.value = event.data as PlatformStatus[] }),
    Events.On('platform:event', event => { events.value = [...events.value, event.data as LiveEvent].slice(-200) }),
    Events.On('video:queue-snapshot', event => { video.value = event.data as VideoSnapshot }),
    Events.On('bilibili-player-state', event => {
      if (video.value) video.value = { ...video.value, playback: event.data as VideoSnapshot['playback'] }
    }),
    Events.On('monitor:metrics', event => { metrics.value = event.data as Metrics; lastUpdated.value = new Date() }),
    Events.On('monitor:webview2', event => { webView2Instances.value = event.data as WebView2Instance[] }),
    Events.On('monitor:game-services', event => { gameServices.value = event.data as GameServicesSnapshot }),
  ]
  void refreshAll()
})
onUnmounted(() => {
  if (onCoreStatus) window.removeEventListener('mylivehub:core-status', onCoreStatus)
  if (onMusicSnapshot) window.removeEventListener('mylivehub:music-view-snapshot', onMusicSnapshot)
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <section class="monitor-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">LIVE SYSTEM OBSERVABILITY</p>
        <h2>实时监控</h2>
        <p class="muted">只读查看服务、直播连接、互动事件和点播状态，不在此页面执行控制操作。</p>
      </div>
      <div class="refresh-meta">
        <span>状态变化原生推送；系统资源按采样间隔更新</span>
        <span>最近更新：{{ lastUpdated?.toLocaleTimeString() ?? '—' }}</span>
        <el-button :loading="refreshing" @click="refreshAll">立即刷新</el-button>
      </div>
    </header>

    <el-alert v-for="(message, name) in errors" :key="name" :title="`${name}读取失败：${message}`" type="warning" :closable="false" show-icon />

    <div class="summary-grid">
      <el-card shadow="never" class="metric-card"><span>核心服务</span><strong>{{ coreStatusText }}</strong><small>配置版本 {{ core?.config_version ?? '—' }}</small></el-card>
      <el-card shadow="never" class="metric-card"><span>直播平台</span><strong>{{ connectedPlatforms }} / {{ platforms.length }}</strong><small>已连接 / 已注册</small></el-card>
      <el-card shadow="never" class="metric-card"><span>功能模块</span><strong>{{ runningModules }} / {{ modules.length }}</strong><small>{{ failedModules }} 个模块异常</small></el-card>
      <el-card shadow="never" class="metric-card"><span>事件缓存</span><strong>{{ events.length }}</strong><small>弹幕 {{ eventCounts.danmaku ?? 0 }} · 礼物 {{ eventCounts.gift ?? 0 }} · SC {{ eventCounts.super_chat ?? 0 }}</small></el-card>
    </div>

    <div class="content-grid">
      <el-card shadow="never">
        <template #header><div class="card-heading"><strong>直播平台连接</strong><el-tag size="small">{{ platforms.length }} 个适配器</el-tag></div></template>
        <el-table :data="platforms" size="small" empty-text="暂无已注册的平台">
          <el-table-column prop="platform_id" label="平台" min-width="110" />
          <el-table-column label="连接状态" width="110"><template #default="{ row }"><el-tag :type="statusType(row.status)" size="small">{{ row.status }}</el-tag></template></el-table-column>
          <el-table-column prop="live_status" label="直播状态" width="110" />
          <el-table-column prop="error" label="异常信息" min-width="150" show-overflow-tooltip />
        </el-table>
      </el-card>

      <el-card shadow="never">
        <template #header><div class="card-heading"><strong>功能模块状态</strong><el-tag size="small">{{ modules.length }} 个模块</el-tag></div></template>
        <el-table :data="modules" size="small" empty-text="暂无模块数据">
          <el-table-column label="模块" min-width="130"><template #default="{ row }">{{ moduleLabel(row.name) }}</template></el-table-column>
          <el-table-column label="状态" width="100"><template #default="{ row }"><el-tag :type="statusType(row.status)" size="small">{{ row.status }}</el-tag></template></el-table-column>
          <el-table-column prop="error" label="错误信息" min-width="150" show-overflow-tooltip />
        </el-table>
      </el-card>
    </div>

    <div class="content-grid">
      <el-card shadow="never">
        <template #header><div class="card-heading"><strong>音乐点播</strong><el-tag :type="musicState === 'playing' ? 'success' : 'info'" size="small">{{ musicState }}</el-tag></div></template>
        <div v-if="currentTrack" class="now-playing"><strong>{{ currentTrack.title }}</strong><span>{{ currentTrack.artist || '未知歌手' }}</span></div>
        <el-empty v-else description="当前没有可读取的播放歌曲" :image-size="56" />
        <div class="queue-meta"><span>待播歌曲</span><strong>{{ musicQueue?.items?.length ?? 0 }}</strong></div>
      </el-card>
      <el-card shadow="never">
        <template #header><div class="card-heading"><strong>视频点播</strong><el-tag :type="video?.playback?.is_playing ? 'success' : 'info'" size="small">{{ videoState }}</el-tag></div></template>
        <div v-if="video?.current" class="now-playing"><strong>{{ video.current.title || video.current.bvid }}</strong><span>{{ video.current.bvid }} · 点播人：{{ video.current.requester }}</span></div>
        <el-empty v-else description="当前没有正在播放的视频" :image-size="56" />
        <div class="queue-meta"><span>待播视频</span><strong>{{ video?.queue_count ?? 0 }}</strong></div>
      </el-card>
    </div>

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
      <template #header>
        <div class="card-heading">
          <strong>WebView2 实例清单</strong>
          <el-tag size="small" type="success">{{ webView2Instances.filter(item => item.kind !== 'Renderer 进程' && item.status !== 'not_created').length }} / {{ webView2Instances.filter(item => item.kind !== 'Renderer 进程').length }} 个已创建</el-tag>
        </div>
      </template>
      <el-table :data="webView2Instances" size="small" row-key="name" empty-text="暂无 WebView2 窗口清单">
        <el-table-column prop="name" label="实例名称" min-width="210" />
        <el-table-column prop="kind" label="类型" width="100" />
        <el-table-column label="PID" width="105"><template #default="{ row }">{{ row.process_id || '—' }}</template></el-table-column>
        <el-table-column label="工作集 (MB)" width="120"><template #default="{ row }">{{ row.process_id ? formatMB(row.working_set_bytes) : '—' }}</template></el-table-column>
        <el-table-column label="私有内存 (MB)" width="130"><template #default="{ row }">{{ row.process_id ? formatMB(row.private_bytes) : '—' }}</template></el-table-column>
        <el-table-column label="当前状态" width="115">
          <template #default="{ row }">
            <el-tag :type="row.kind === 'Renderer 进程' || row.status === 'visible' ? 'success' : row.status === 'hidden' ? 'warning' : 'info'" size="small">
              {{ row.kind === 'Renderer 进程' ? '运行中' : row.status === 'visible' ? '运行中（可见）' : row.status === 'hidden' ? '已创建（隐藏）' : '未创建' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="purpose" label="用途" min-width="330" show-overflow-tooltip />
      </el-table>
      <p class="hint">上方列出应用窗口；“Renderer 进程”行逐个列出当前属于 My-LiveHub 的 WebView2 Renderer PID，并显示该 PID 的工作集与私有内存（MB）。WebView2 可能让多个窗口共享 Renderer，因此不将无法可靠归属的 PID 错配给某个窗口。</p>
    </el-card>


    <el-card shadow="never">
      <template #header><div class="card-heading"><strong>系统资源与运行时间</strong><el-tag size="small" effect="plain">Windows 进程与 Go 运行时</el-tag></div></template>
      <div class="system-grid">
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


  </section>
</template>

<style scoped>
.monitor-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:20px}.eyebrow{margin:0 0 8px;color:var(--el-color-primary);font-size:11px;letter-spacing:.15em}.page-heading h2{margin:0;font-size:25px}.muted,.hint{color:var(--el-text-color-secondary);font-size:13px}.muted{margin:8px 0 0}.refresh-meta{display:flex;align-items:flex-end;flex-direction:column;gap:7px;color:var(--el-text-color-secondary);font-size:12px}.summary-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px}.metric-card{min-width:0}.metric-card span,.system-grid span{display:block;color:var(--el-text-color-secondary);font-size:12px}.metric-card strong{display:block;margin:13px 0 6px;font-size:22px}.metric-card small{color:var(--el-text-color-secondary);font-size:11px}.content-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}.card-heading{display:flex;align-items:center;justify-content:space-between}.now-playing{display:flex;flex-direction:column;gap:6px;min-height:58px}.now-playing span{color:var(--el-text-color-secondary);font-size:12px}.queue-meta{display:flex;justify-content:space-between;align-items:center;padding-top:12px;margin-top:12px;border-top:1px solid var(--el-border-color-lighter);font-size:13px}.shared-health-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:18px;margin-top:16px}.shared-health-grid span,.shared-health-grid small{display:block;color:var(--el-text-color-secondary);font-size:12px}.shared-health-grid strong{display:block;margin:7px 0}.error-text{color:var(--el-color-danger);font-size:12px}.system-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:18px}.system-grid strong{display:block;margin-top:7px;font-size:18px;font-variant-numeric:tabular-nums}.hint{margin:16px 0 0;font-size:12px}.refresh-meta span{white-space:nowrap}
@media(max-width:1100px){.summary-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.content-grid{grid-template-columns:1fr}.system-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:700px){.page-heading{flex-direction:column}.refresh-meta{align-items:flex-start}.summary-grid{grid-template-columns:1fr 1fr}.system-grid{grid-template-columns:1fr 1fr}}
</style>
