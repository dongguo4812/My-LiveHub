<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import { coreModules } from '../services/coreStatus'
import { getLive2DSettings, updateLive2DSettings } from '../services/live2d'
import { getLive2DMicrophoneState, setLive2DMicrophonePreference, updateLive2DMicrophoneConfig, startLive2DMicrophone, stopLive2DMicrophone } from '../services/live2dMicrophone'
const loading = ref<Record<string, boolean>>({})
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
  music: { title: '音乐播放', description: '控制弹幕点歌监听与播放服务。停止时会结束当前播放并清空待播队列。', controllable: true },\n  mv: { title: 'MV', description: '独立的网易云 MV 搜索、播放、扫码登录和本地/远程收藏服务。', controllable: true },
  video: { title: '视频点播', description: '控制视频点播事件监听与待播队列。停止时清空待播队列，重新启动后可继续点播。', controllable: true },
  live2d: { title: 'Live2D', description: '控制 Live2D 模型资源服务及场景展示。', controllable: true },
  'lol-hex-display': { title: 'LOL Hex', description: '控制内置 LOL Hex 服务。启动后提供海克斯识别、战绩条和综合展示图层；应用启动时不会自动启动。', controllable: true },
  tft: { title: 'LOL TFT', description: '独立 TFT 模块。启动后可读取当前账号段位与对局战绩。', controllable: true },
}
const modules = computed(() => {
  const result = coreModules.value
    .filter(item => info[item.name]?.controllable)
    .map(item => ({ ...item, ...info[item.name] }))
  const tftIndex = result.findIndex(item => item.name === 'tft')
  const hexIndex = result.findIndex(item => item.name === 'lol-hex-display')
  if (tftIndex >= 0 && hexIndex >= 0 && tftIndex !== hexIndex + 1) {
    const [tft] = result.splice(tftIndex, 1)
    result.splice(result.findIndex(item => item.name === 'lol-hex-display') + 1, 0, tft)
  }
  return result
})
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
    const moduleList = await CoreService.GetModules()
    coreModules.value = moduleList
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
    else {
      await CoreService.StartModule(name)
      await refresh()
    }
    if (status === 'running') await refresh()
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
.modules-page{display:flex;flex-direction:column;gap:22px}.page-heading{display:flex;justify-content:space-between;align-items:center;gap:16px}.page-heading h2{margin:0;font-size:24px}.page-heading p{margin:9px 0 0;color:var(--el-text-color-secondary)}.module-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(290px,1fr));gap:16px}.module-card{min-width:0}.module-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:12px}.module-heading h3{margin:0;font-size:17px}.module-heading small{display:block;margin-top:5px;color:var(--el-text-color-secondary)}.module-card p{min-height:42px;color:var(--el-text-color-secondary);font-size:13px;line-height:1.6}.module-actions{display:flex;align-items:flex-start;gap:8px;margin-top:16px}.mic-control{display:flex;flex-direction:column;align-items:center;gap:6px}
</style>
