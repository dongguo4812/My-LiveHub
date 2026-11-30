<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import * as TFTService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/games/tft/tftservice.js'
import { coreModules } from '../services/coreStatus'
import { getLive2DSettings, updateLive2DSettings } from '../services/live2d'
import { getLive2DMicrophoneState, setLive2DMicrophonePreference, updateLive2DMicrophoneConfig, startLive2DMicrophone, stopLive2DMicrophone } from '../services/live2dMicrophone'
const loading = ref<Record<string, boolean>>({})
const tftHealth = ref<{ status: string; ranked_mode: string; data_directory_ready: boolean; cache_directory_ready: boolean; log_directory_ready: boolean; error?: string } | null>(null)
const tftHealthStatus = (status: string) => ({ ready: '运行环境就绪', stopped: '已停止', starting: '初始化中', stopping: '停止中', failed: '初始化失败', unavailable: '不可用' } as Record<string, string>)[status] ?? status
const microphoneState = getLive2DMicrophoneState()
const microphoneLoading = computed(() => microphoneState.starting)
const microphoneActive = computed(() => microphoneState.active)
const microphoneError = computed(() => microphoneState.error)

async function toggleModuleMicrophone() {
  if (microphoneState.starting) return
  if (microphoneState.active) {
    setLive2DMicrophonePreference(false)
    stopLive2DMicrophone()
    try {
      const config = await getLive2DSettings()
      const next = { ...config, microphone_enabled: false }
      updateLive2DMicrophoneConfig(next)
      await updateLive2DSettings(next)
    } catch (error) {
      ElMessage.error('保存麦克风设置失败：' + String(error))
    }
    return
  }
  const live2d = modules.value.find(item => item.name === 'live2d')
  if (live2d?.status !== 'running') {
    ElMessage.error('请先启动 Live2D 模块')
    return
  }
  await startLive2DMicrophone()
  if (microphoneState.active) {
    setLive2DMicrophonePreference(true)
    try {
      const config = await getLive2DSettings()
      const next = { ...config, microphone_enabled: true }
      updateLive2DMicrophoneConfig(next)
      await updateLive2DSettings(next)
      ElMessage.success('麦克风已启动')
    } catch (error) {
      microphoneState.error = '保存麦克风设置失败：' + String(error)
    }
  } else if (microphoneState.error) {
    ElMessage.error('启动麦克风失败：' + microphoneState.error)
  }
}
const info: Record<string, { title: string; description: string; controllable: boolean }> = {
  'platform-connections': { title: '直播平台连接', description: '平台适配器生命周期；具体直播间连接仍在平台管理中操作。', controllable: false },
  voice: { title: '语音播报', description: '控制弹幕事件语音播报服务。', controllable: true },
  music: { title: '音乐播放', description: '控制弹幕点歌监听与播放服务。停止时会结束当前播放并清空待播队列。', controllable: true },
  video: { title: '视频点播', description: '控制视频点播事件监听与待播队列。停止时清空待播队列，重新启动后可继续点播。', controllable: true },
  live2d: { title: 'Live2D', description: '控制 Live2D 模型资源服务及场景展示。', controllable: true },
  'lol-hex-display': { title: 'LOL Hex', description: '控制内置 LOL Hex 服务。启动后提供海克斯识别、战绩条和综合展示图层；应用启动时不会自动启动。', controllable: true },
  tft: { title: '云顶之弈', description: '独立 TFT 模块。启动时准备专属数据、缓存和日志目录，并提供独立健康状态；当前尚未启动 LCU 数据轮询或战绩条。', controllable: true },
}
const modules = computed(() => coreModules.value.filter(item => info[item.name]?.controllable).map(item => ({ ...item, ...info[item.name] })))
const statusText = (s: string) => ({ registered: '待启动', starting: '启动中', running: '运行中', stopping: '停止中', stopped: '已停止', failed: '启动失败' } as Record<string,string>)[s] ?? s
const statusType = (s: string) => s === 'running' ? 'success' : s === 'failed' ? 'danger' : ['starting','stopping'].includes(s) ? 'warning' : 'info'
function moduleErrorMessage(name: string, error: unknown) {
  const message = error instanceof Error ? error.message : String(error)
  return name === 'lol-hex-display'
    ? message.replace(/^stop module \"lol-hex-display\": /, '停止 LOL Hex 模块失败：')
    : message
}
async function refresh() {
  try {
    const [moduleList, health] = await Promise.all([CoreService.GetModules(), TFTService.GetHealth()])
    coreModules.value = moduleList
    tftHealth.value = health
  } catch (e) { ElMessage.error(e instanceof Error ? e.message : String(e)) }
}

async function initializeMicrophoneState() {
  try {
    const config = await getLive2DSettings()
    updateLive2DMicrophoneConfig(config)
    const live2d = modules.value.find(item => item.name === 'live2d')
    if (live2d?.status === 'running' && config.microphone_enabled && !microphoneState.active) {
      await startLive2DMicrophone()
    }
  } catch {
    // Live2D settings may not be available during early startup; the Live2D page retries initialization.
  }
}

async function toggle(name: string, status: string) {
  if (loading.value[name]) return
  if (status === 'running') {
    try { await ElMessageBox.confirm('停止模块可能中断正在进行的功能，确定继续吗？', '停止模块', { type: 'warning', confirmButtonText: '停止', cancelButtonText: '取消' }) }
    catch { return }
  }
  loading.value = { ...loading.value, [name]: true }
  try {
    if (status === 'running') {
      if (name === 'live2d') stopLive2DMicrophone()
      await CoreService.StopModule(name)
    }
    else await CoreService.StartModule(name)
    await refresh()
    ElMessage.success(status === 'running' ? '模块已停止' : '模块已启动')
  } catch (e) {
    await refresh()
    ElMessage.error(moduleErrorMessage(name, e))
  } finally { loading.value = { ...loading.value, [name]: false } }
}
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void (async () => {
    await refresh()
    await initializeMicrophoneState()
  })()
  timer = setInterval(() => void refresh(), 3000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
<template>
  <section class="modules-page">
    <header class="page-heading"><div><h2>功能模块</h2><p>这里可以独立启动或停止各功能模块。模块停止不会关闭 My-LiveHub。</p></div><el-button @click="refresh">刷新状态</el-button></header>
    <div class="module-grid">
      <el-card v-for="item in modules" :key="item.name" shadow="never" class="module-card">
        <div class="module-heading"><div><h3>{{ item.title }}</h3><small>{{ item.name }}</small></div><el-tag :type="statusType(item.status)">{{ statusText(item.status) }}</el-tag></div>
        <p>{{ item.description }}</p>
        <div v-if="item.name === 'tft' && tftHealth" class="tft-health">
          <div class="tft-health-row"><span>运行环境</span><el-tag :type="tftHealth.status === 'ready' ? 'success' : tftHealth.status === 'failed' ? 'danger' : 'info'" size="small">{{ tftHealthStatus(tftHealth.status) }}</el-tag></div>
          <div class="tft-health-row"><span>数据目录</span><el-tag :type="tftHealth.data_directory_ready ? 'success' : 'info'" size="small">{{ tftHealth.data_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
          <div class="tft-health-row"><span>缓存目录</span><el-tag :type="tftHealth.cache_directory_ready ? 'success' : 'info'" size="small">{{ tftHealth.cache_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
          <div class="tft-health-row"><span>日志目录</span><el-tag :type="tftHealth.log_directory_ready ? 'success' : 'info'" size="small">{{ tftHealth.log_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
          <el-alert v-if="tftHealth.error" :title="tftHealth.error" type="error" :closable="false" show-icon />
        </div>
        <el-alert v-if="item.error" :title="moduleErrorMessage(item.name, item.error)" type="error" :closable="false" show-icon />
        <div class="module-actions">
          <el-button v-if="item.controllable" :type="item.status === 'running' ? 'danger' : 'primary'" :loading="loading[item.name]" :disabled="loading[item.name] || ['starting','stopping'].includes(item.status)" @click="toggle(item.name, item.status)">{{ item.status === 'stopping' ? '停止中' : item.status === 'starting' ? '启动中' : item.status === 'running' ? '停止模块' : '启动模块' }}</el-button>
          <div v-if="item.name === 'live2d'" class="mic-control">
            <el-button :type="microphoneActive ? 'danger' : 'success'" plain :loading="microphoneLoading" :disabled="microphoneLoading || (item.status !== 'running' && !microphoneActive)" @click="toggleModuleMicrophone">{{ microphoneActive ? '关闭麦克风' : '启动麦克风' }}</el-button>
            <el-tag :type="microphoneActive ? 'success' : 'info'" size="small" class="mic-state">{{ microphoneActive ? '麦克风采集中' : '麦克风未启动' }}</el-tag>
          </div>
        </div>
        <el-alert v-if="item.name === 'live2d' && microphoneError" :title="microphoneError" type="error" :closable="false" show-icon class="mic-error" />
      </el-card>
    </div>
    <el-empty v-if="modules.length === 0" description="尚未读取到模块状态" />
  </section>
</template>
<style scoped>
.modules-page{display:flex;flex-direction:column;gap:22px}.page-heading{display:flex;justify-content:space-between;align-items:center;gap:16px}.page-heading h2{margin:0;font-size:24px}.page-heading p{margin:9px 0 0;color:var(--el-text-color-secondary)}.module-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(290px,1fr));gap:16px}.module-card{min-width:0}.module-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:12px}.module-heading h3{margin:0;font-size:17px}.module-heading small{display:block;margin-top:5px;color:var(--el-text-color-secondary)}.module-card p{min-height:42px;color:var(--el-text-color-secondary);font-size:13px;line-height:1.6}.module-actions{display:flex;align-items:flex-start;gap:8px;margin-top:16px}.tft-health{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px;padding:10px 0;border-top:1px solid var(--el-border-color-lighter)}.tft-health-row{display:flex;align-items:center;justify-content:space-between;gap:8px;font-size:12px;color:var(--el-text-color-secondary)}.mic-control{display:flex;flex-direction:column;align-items:center;gap:6px}
</style>
