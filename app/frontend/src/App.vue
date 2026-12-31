<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Events } from '@wailsio/runtime'
import { useRoute, useRouter } from 'vue-router'
import brandIcon from '../../build/icon.png'
import {
  HomeFilled, DataLine, Connection, ChatDotRound, User, SetUp,
  Grid, Monitor, Setting, Document, Fold, Expand, Microphone, Headset, VideoPlay,
} from '@element-plus/icons-vue'
import { applyCoreStatusSnapshot, coreModules, coreStatus, refreshCoreStatus, type CoreStatusPush } from './services/coreStatus'
import { getLive2DSettings } from './services/live2d'
import { getLive2DMicrophoneState, updateLive2DMicrophoneConfig, startLive2DMicrophone } from './services/live2dMicrophone'
import { RecordFrontendHeartbeat } from '../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'

const route = useRoute()
const router = useRouter()
const collapsed = ref(false)
const activeTitle = computed(() => String(route.meta.title ?? '总览'))
const coreStatusText = computed(() => {
  const labels: Record<string, string> = {
    created: '核心待启动',
    starting: '核心启动中',
    running: '核心运行中',
    stopping: '核心停止中',
    stopped: '核心已停止',
    failed: '核心启动失败',
  }
  return coreStatus.value ? labels[coreStatus.value.status] ?? '核心状态未知' : '正在获取核心状态'
})
const coreStatusClass = computed(() => coreStatus.value?.status ?? 'unknown')

const groups = [
  { title: '工作台', items: [{ path: '/', title: '总览', icon: HomeFilled }, { path: '/monitor', title: '实时监控', icon: DataLine }] },
  { title: '直播接入', items: [{ path: '/platforms', title: '平台管理', icon: Connection }] },
  { title: '互动中心', items: [{ path: '/events', title: '事件中心', icon: ChatDotRound }, { path: '/users', title: '用户管理', icon: User }, { path: '/rules', title: '互动规则', icon: SetUp }] },
  { title: '功能模块', items: [{ path: '/modules', title: '功能模块', icon: Grid }, { path: '/danmaku', title: '弹幕显示', icon: ChatDotRound }, { path: '/voice', title: '语音播报', icon: Microphone }, { path: '/music', title: '音乐播放', icon: Headset }, { path: '/mv', title: 'MV', icon: VideoPlay }, { path: '/video', title: '视频点播', icon: VideoPlay }, { path: '/live2d', title: 'Live2D', icon: Monitor }, { path: '/lol-hex', title: 'LOL Hex', icon: Grid }, { path: '/tft', title: 'LOL TFT', icon: Grid } ] },
  { title: '展示管理', items: [{ path: '/layouts', title: '综合展示', icon: Monitor }] },
  { title: '扩展中心', items: [{ path: '/extensions', title: '扩展管理', icon: Grid }] },
  { title: '系统管理', items: [{ path: '/settings', title: '系统设置', icon: Setting }, { path: '/logs', title: '日志诊断', icon: Document }] },
]

let frontendHeartbeatTimer: ReturnType<typeof setInterval> | undefined
const appMemoryDiagnosticsEnabled = import.meta.env.VITE_MUSIC_MEMORY_DIAGNOSTICS === '1'
let coreStatusRefreshCalls = 0
let coreStatusNativeMessagesReceived = 0
let frontendHeartbeatCalls = 0
let frontendHeartbeatNativeMessagesSent = 0
let voiceAudioInitialized = false
let mainWindowInitialized = false
let microphoneRestorePromise: Promise<void> | null = null
const live2DMicrophoneState = getLive2DMicrophoneState()

async function restoreLive2DMicrophone() {
  if (!mainWindowInitialized || microphoneRestorePromise || live2DMicrophoneState.active || live2DMicrophoneState.starting) return
  const live2d = coreModules.value.find(item => item.name === 'live2d')
  if (live2d?.status !== 'running') return
  microphoneRestorePromise = (async () => {
    try {
      const config = await getLive2DSettings()
      updateLive2DMicrophoneConfig(config)
      if (config.microphone_enabled && !live2DMicrophoneState.active && !live2DMicrophoneState.starting) {
        await startLive2DMicrophone()
      }
    } catch (error) {
      console.warn('failed to restore Live2D microphone preference:', error)
    }
  })().finally(() => { microphoneRestorePromise = null })
}

watch(coreModules, () => { void restoreLive2DMicrophone() }, { deep: true })
let unsubscribeTrayUpdate: (() => void) | undefined
function navigate(path: string) { router.push(path) }
function logPollingWarning(...values: unknown[]) {
  if (window.myLiveHubLog) window.myLiveHubLog.polling('frontend', 'WARN', ...values)
  else console.warn(...values)
}
function refreshCoreStatusWithDiagnostics() {
  if (appMemoryDiagnosticsEnabled) coreStatusRefreshCalls++
  return refreshCoreStatus()
}
function handleCoreStatusPush(event: Event) {
  const snapshot = (event as CustomEvent<CoreStatusPush>).detail
  if (!snapshot || typeof snapshot !== 'object') return
  coreStatusNativeMessagesReceived++
  applyCoreStatusSnapshot(snapshot)
}
function recordFrontendHeartbeatWithDiagnostics() {
  if (appMemoryDiagnosticsEnabled) frontendHeartbeatCalls++
  const nativeWebView = (window as Window & { chrome?: { webview?: { postMessage?: (message: string) => void } } }).chrome?.webview
  if (typeof nativeWebView?.postMessage === 'function') {
    try {
      nativeWebView.postMessage(JSON.stringify({ type: 'mylivehub:frontend-heartbeat' }))
      if (appMemoryDiagnosticsEnabled) frontendHeartbeatNativeMessagesSent++
      return Promise.resolve()
    } catch (error) {
      logPollingWarning('native frontend heartbeat failed; falling back to Wails binding:', error)
    }
  }
  return RecordFrontendHeartbeat()
}

onMounted(async () => {
  await router.isReady()
  unsubscribeTrayUpdate = Events.On('tray-check-updates', () => {
    // Wails broadcasts events to every WebView. Auxiliary standalone windows
    // (danmaku overlay, desktop lyrics, scene output, etc.) must never navigate
    // in response to a main-window tray command.
    if (route.meta.standalone) return
    void router.push({ path: '/settings', query: { ...route.query, checkUpdate: String(Date.now()) } })
  })
  // Standalone windows must not initialize main-window audio listeners or services.
  if (route.meta.standalone || route.path.startsWith('/scene/')) return
  window.addEventListener('mylivehub:core-status', handleCoreStatusPush)
  mainWindowInitialized = true
  console.info('main frontend mounted; heartbeat monitoring enabled')
  void recordFrontendHeartbeatWithDiagnostics().catch(error => console.warn('initial frontend heartbeat failed:', error))
  frontendHeartbeatTimer = setInterval(() => recordFrontendHeartbeatWithDiagnostics().catch(error => logPollingWarning('frontend heartbeat failed:', error)), 10_000)
  const voiceAudio = await import('./services/voiceAudio')
  voiceAudio.initializeVoiceAudio()
  voiceAudioInitialized = true
  // Restore only when the user previously enabled audio output. The browser
  // may reject this without a fresh gesture; the UI reflects the real state.
  void voiceAudio.restoreVoiceAudioPreference()
  await refreshCoreStatusWithDiagnostics()
  await restoreLive2DMicrophone()
  if (appMemoryDiagnosticsEnabled) {
    Object.defineProperty(window, '__myLiveHubAppPollingDiagnostics', {
      configurable: false,
      value: () => ({
        core_status_calls: coreStatusRefreshCalls,
        core_status_native_messages_received: coreStatusNativeMessagesReceived,
        heartbeat_calls: frontendHeartbeatCalls,
        heartbeat_native_messages_sent: frontendHeartbeatNativeMessagesSent,
        core_status_timer_active: false,
        heartbeat_timer_active: frontendHeartbeatTimer !== undefined,
        stop_polling: () => {},
        start_polling: () => {},
      }),
    })
  }
})
onUnmounted(() => {
  unsubscribeTrayUpdate?.()
  window.removeEventListener('mylivehub:core-status', handleCoreStatusPush)
  if (voiceAudioInitialized) void import('./services/voiceAudio').then(module => module.disposeVoiceAudio())
  if (frontendHeartbeatTimer) clearInterval(frontendHeartbeatTimer)
})
</script>

<template>
  <router-view v-if="route.meta.standalone" />
  <el-container v-else class="shell">
    <el-aside :width="collapsed ? '68px' : '226px'" class="sidebar">
      <div class="brand">
        <div class="brand-mark"><img :src="brandIcon" alt="My-LiveHub" /></div>
        <div v-if="!collapsed" class="brand-copy">
          <strong>My-LiveHub</strong>
          <small>LIVE CONTROL CENTER</small>
        </div>
      </div>
      <el-scrollbar class="nav-scroll">
        <section v-for="group in groups" :key="group.title" class="nav-group">
          <div v-if="!collapsed" class="nav-label">{{ group.title }}</div>
          <button
            v-for="item in group.items"
            :key="item.path"
            class="nav-item"
            :class="{ active: route.path === item.path || (item.path === '/mv' && route.path.startsWith('/mv/')) }"
            :title="collapsed ? item.title : undefined"
            @click="navigate(item.path)"
          >
            <el-icon><component :is="item.icon" /></el-icon>
            <span v-if="!collapsed">{{ item.title }}</span>
          </button>
        </section>
      </el-scrollbar>
      <button class="collapse-button" @click="collapsed = !collapsed">
        <el-icon><component :is="collapsed ? Expand : Fold" /></el-icon>
        <span v-if="!collapsed">收起导航</span>
      </button>
    </el-aside>

    <el-container class="main-column">
      <el-header class="topbar">
        <div class="breadcrumb"><span>My-LiveHub</span><b>/</b><strong>{{ activeTitle }}</strong></div>
        <div class="system-status">
          <span class="status-dot" :class="coreStatusClass"></span><span>{{ coreStatusText }}</span>
        </div>
      </el-header>
      <el-main class="workspace">
        <router-view v-slot="{ Component }">
          <KeepAlive include="Live2DView,MVView,MVFavoritesView">
            <component :is="Component" />
          </KeepAlive>
        </router-view>
      </el-main>
      <footer class="footer">
        <span>My-LiveHub · 本地桌面版</span>
        <span>核心服务运行状态实时同步</span>
      </footer>
    </el-container>
  </el-container>
</template>
