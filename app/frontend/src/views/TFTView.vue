<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import * as TFTService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/games/tft/tftservice.js'

type TFTHealth = {
  status: string
  ranked_mode: string
  data_directory_ready: boolean
  cache_directory_ready: boolean
  log_directory_ready: boolean
  error?: string
}

const health = ref<TFTHealth | null>(null)
const moduleStatus = ref('stopped')
const busy = ref(false)
const statusLabels: Record<string, string> = {
  registered: '待启动',
  starting: '启动中',
  running: '运行中',
  stopping: '停止中',
  stopped: '已停止',
  failed: '启动失败',
}
const healthLabels: Record<string, string> = {
  ready: '运行环境就绪',
  stopped: '已停止',
  starting: '初始化中',
  stopping: '停止中',
  failed: '初始化失败',
  unavailable: '不可用',
}
const modeLabel = (mode: string) => mode === 'double_up' ? '双人排位' : mode === 'solo' ? '单人排位' : '未配置'
const healthType = (status: string) => status === 'ready' ? 'success' : status === 'failed' ? 'danger' : 'info'

async function refresh() {
  try {
    const [modules, snapshot] = await Promise.all([CoreService.GetModules(), TFTService.GetHealth()])
    moduleStatus.value = modules.find(item => item.name === 'tft')?.status ?? 'unavailable'
    health.value = snapshot
  } catch (error) {
    ElMessage.error('读取 TFT 模块状态失败：' + String(error))
  }
}

async function toggleModule() {
  if (busy.value) return
  busy.value = true
  try {
    if (moduleStatus.value === 'running') await CoreService.StopModule('tft')
    else await CoreService.StartModule('tft')
    await refresh()
    ElMessage.success(moduleStatus.value === 'running' ? 'TFT 模块已启动' : 'TFT 模块已停止')
  } catch (error) {
    await refresh()
    ElMessage.error('TFT 模块操作失败：' + String(error))
  } finally {
    busy.value = false
  }
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void refresh()
  timer = setInterval(() => void refresh(), 3000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <section class="tft-page">
    <header class="page-heading">
      <div>
        <h2>云顶之弈</h2>
        <p>独立 TFT 模块状态。此阶段只建立模块运行环境，不会自动连接客户端或执行后台采集。</p>
      </div>
      <el-button :type="moduleStatus === 'running' ? 'danger' : 'primary'" :loading="busy" :disabled="busy || ['starting', 'stopping'].includes(moduleStatus)" @click="toggleModule">
        {{ moduleStatus === 'running' ? '停止模块' : '启动模块' }}
      </el-button>
    </header>

    <el-card shadow="never" class="health-card">
      <div class="health-heading">
        <div>
          <h3>模块健康状态</h3>
          <p>模块生命周期：{{ statusLabels[moduleStatus] ?? moduleStatus }}</p>
        </div>
        <el-tag :type="healthType(health?.status ?? 'unavailable')">{{ healthLabels[health?.status ?? 'unavailable'] ?? '状态未知' }}</el-tag>
      </div>
      <div v-if="health" class="health-grid">
        <div class="health-item"><span>当前排位模式</span><strong>{{ modeLabel(health.ranked_mode) }}</strong></div>
        <div class="health-item"><span>数据目录</span><el-tag :type="health.data_directory_ready ? 'success' : 'info'" size="small">{{ health.data_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
        <div class="health-item"><span>缓存目录</span><el-tag :type="health.cache_directory_ready ? 'success' : 'info'" size="small">{{ health.cache_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
        <div class="health-item"><span>日志目录</span><el-tag :type="health.log_directory_ready ? 'success' : 'info'" size="small">{{ health.log_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
      </div>
      <el-alert v-if="health?.error" :title="health.error" type="error" :closable="false" show-icon />
      <el-empty v-else-if="!health" description="正在读取 TFT 健康状态" />
    </el-card>

    <el-card shadow="never" class="scope-card">
      <h3>当前阶段范围</h3>
      <ul>
        <li>独立配置、数据、缓存和日志命名空间已建立。</li>
        <li>模块启停和资源取消边界已建立；停止不会删除历史数据。</li>
        <li>国服 LCU/SGP 数据接入、队列分类、段位与战绩条将在后续阶段实现。</li>
        <li>海克斯 OCR 和 OBS 展示不在当前阶段启动。</li>
      </ul>
      <p>国服接口验证请使用独立的“TFT 数据诊断”页面。</p>
    </el-card>
  </section>
</template>

<style scoped>
.tft-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.page-heading h2{margin:0;font-size:24px}.page-heading p{margin:8px 0 0;color:var(--el-text-color-secondary);font-size:13px}.health-heading{display:flex;align-items:center;justify-content:space-between;gap:12px}.health-heading h3,.scope-card h3{margin:0;font-size:17px}.health-heading p{margin:7px 0 0;color:var(--el-text-color-secondary);font-size:13px}.health-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:12px;margin-top:22px}.health-item{display:flex;align-items:center;justify-content:space-between;gap:10px;padding:12px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.health-item span{font-size:13px;color:var(--el-text-color-secondary)}.health-item strong{font-size:13px}.scope-card ul{padding-left:20px;color:var(--el-text-color-secondary);font-size:13px;line-height:2}.scope-card p{margin:12px 0 0;color:var(--el-text-color-secondary);font-size:13px}
</style>
