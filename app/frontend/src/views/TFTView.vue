<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Events } from '@wailsio/runtime'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import * as TFTService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/tft/tftservice.js'
import * as SceneService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/sceneservice.js'
import * as GameServicesMonitorService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/gameservicesmonitorservice.js'

type GameServicesSnapshot = Awaited<ReturnType<typeof GameServicesMonitorService.GetSnapshot>>
type TFTHealth = {
  status: string
  ranked_mode: string
  data_directory_ready: boolean
  cache_directory_ready: boolean
  log_directory_ready: boolean
  error?: string
  lcu_available: boolean
  lcu_message: string
  tft_process_running: boolean
  tft_window_found: boolean
  tft_window_title?: string
  tft_detection_error?: string
}
type TFTSettings = { ranked_mode: string; max_games: number; batch_gap_min: number }
type TFTRank = { queue_type?: string; tier?: string; division?: string; league_points?: number; wins?: number; losses?: number; fields?: string[] }
type TFTMatch = { match_id: string; placement: number; game_start_ms: number; duration_ms: number; queue_id: string; game_version?: string; set_name?: string; augments?: string[] }
type TFTBatch = { average_placement: number; current_batch_count: number; total_match_count: number; current_batch_started_at: number; manual_boundary_ms: number; batch_gap_min: number; recent_matches: TFTMatch[] }
type TFTHistory = { mode: string; rank_status: string; source: string; updated_at: string; ranked: TFTRank; matches: TFTMatch[]; warning?: string; batch: TFTBatch }

const health = ref<TFTHealth | null>(null)
const gameServices = ref<GameServicesSnapshot | null>(null)
type TFTAugmentIndexResult = { set_number: number; set_names: string[]; augment_count: number; downloaded_icons: number; missing_icons: number; updated_at: string }
type TFTAugmentIndex = { set_number: number; set_names?: string[]; augment_count: number; missing_asset_count: number; updated_at: string; augments: Array<{ api_name: string; name: string; icon?: string; level?: string }> }
const augmentIndex = ref<TFTAugmentIndex | null>(null)
const augmentBusy = ref(false)
type TFTRecognitionItem = { name?: string; api_name?: string; icon?: string; icon_data_url?: string; level?: string; box?: Array<{x:number;y:number}>; text: string; reason?: string; ocr_confidence: number; match_confidence: number; recognized: boolean }
type TFTRecognition = { image_path: string; thumbnail_data_url?: string; status: string; set_number: number; recognized_at: string; items: TFTRecognitionItem[]; ocr_text: string; error?: string }
const captureBusy = ref(false)
const recognitionHistory = ref<TFTRecognition[]>([])
const latestRecognition = computed(() => recognitionHistory.value[0] ?? null)

const augmentResetBusy = ref(false)
const augmentUpdatedAt = computed(() => augmentIndex.value?.updated_at ? new Date(augmentIndex.value.updated_at).toLocaleString() : '尚未建立索引')

async function loadCaptureSettings() {
  try { recognitionHistory.value = await TFTService.GetRecognitionHistory() }
  catch (error) { ElMessage.error('读取 TFT 海克斯识别记录失败：' + String(error)) }
}
async function captureAndRecognize() {
  if (captureBusy.value) return
  captureBusy.value = true
  try {
    const result = await TFTService.CaptureAndRecognize() as TFTRecognition
    recognitionHistory.value = [result, ...recognitionHistory.value.filter(item => item.recognized_at !== result.recognized_at)].slice(0, 50)
    ElMessage.success(result.status === 'recognized' ? '截图识别完成' : '截图完成，但没有可靠匹配的海克斯')
  } catch (error) {
    if (!String(error).includes('已取消')) ElMessage.error('TFT 截图识别失败：' + String(error))
  } finally { captureBusy.value = false }
}
function recognitionImageError(event: Event, record: TFTRecognition) {
  const image = event.target as HTMLImageElement
  if (record.thumbnail_data_url && image.src !== record.thumbnail_data_url) {
    image.src = record.thumbnail_data_url
    return
  }
  image.style.display = 'none'
}
async function refreshRecognitionHistory() {
  try { recognitionHistory.value = await TFTService.GetRecognitionHistory() } catch { /* 保留当前结果 */ }
}
async function deleteRecognition(record: TFTRecognition) {
  try {
    await TFTService.DeleteRecognition(record.image_path)
    recognitionHistory.value = recognitionHistory.value.filter(item => item.image_path !== record.image_path)
    ElMessage.success('该截图及识别记录已删除')
  } catch (error) { ElMessage.error('删除截图识别记录失败：' + String(error)) }
}
async function moveRecognition(record: TFTRecognition, direction: 'up' | 'down') {
  try {
    await TFTService.MoveRecognition(record.image_path, direction)
    await refreshRecognitionHistory()
  } catch (error) { ElMessage.error('调整截图顺序失败：' + String(error)) }
}
async function clearRecognitionHistory() {
  if (!recognitionHistory.value.length) return
  if (!window.confirm('确定清空所有 TFT 海克斯截图和识别记录？不会删除 Set 索引、海克斯图标缓存或战绩数据。')) return
  try {
    await TFTService.ClearRecognitionHistoryAndScreenshots()
    recognitionHistory.value = []
    ElMessage.success('TFT 截图和识别记录已清空')
  } catch (error) { ElMessage.error('清空 TFT 截图和识别记录失败：' + String(error)) }
}

async function loadAugmentIndex() {
  try { augmentIndex.value = await TFTService.GetAugmentIndex() }
  catch (error) { ElMessage.error('读取海克斯索引失败：' + String(error)) }
}
async function updateAugmentIndex() {
  if (augmentBusy.value || augmentResetBusy.value) return
  augmentBusy.value = true
  try {
    const result = await TFTService.UpdateAugmentIndex() as TFTAugmentIndexResult
    await loadAugmentIndex()
    ElMessage.success(`海克斯索引已更新：Set ${result.set_number}，${result.augment_count} 条记录，下载图标 ${result.downloaded_icons} 个，缺失 ${result.missing_icons} 个`)
  } catch (error) { ElMessage.error('检查并更新海克斯索引失败：' + String(error)) }
  finally { augmentBusy.value = false }
}
async function resetAugmentIndex() {
  if (augmentBusy.value || augmentResetBusy.value) return
  if (!window.confirm('确定重置海克斯索引？此操作会清空海克斯索引、卡片和截图，但不会删除 TFT 战绩、段位图标及设置。')) return
  augmentResetBusy.value = true
  try {
    await TFTService.ResetAugmentIndex()
    augmentIndex.value = null
    await loadAugmentIndex()
    ElMessage.success('海克斯索引、卡片和截图已清空')
  } catch (error) { ElMessage.error('重置海克斯索引失败：' + String(error)) }
  finally { augmentResetBusy.value = false }
}

const settings = ref<TFTSettings>({ ranked_mode: 'solo', max_games: 5, batch_gap_min: 100000 })
const moduleStatus = ref('stopped')
const history = ref<TFTHistory | null>(null)
const busy = ref(false)
const historyBusy = ref(false)
const autoHistoryRefreshDone = ref(false)
let lastHistorySnapshotPollAt = 0
const saving = ref(false)
const settingsLoaded = ref(false)
const rankImageFailed = ref(false)
const statusLabels: Record<string, string> = { registered: '待启动', starting: '启动中', running: '运行中', stopping: '停止中', stopped: '已停止', failed: '启动失败' }
const healthLabels: Record<string, string> = { ready: '运行环境就绪', stopped: '已停止', starting: '初始化中', stopping: '停止中', failed: '初始化失败', unavailable: '不可用' }
const modeLabel = (mode: string) => mode === 'double_up' ? '双人排位' : mode === 'normal' ? '普通匹配' : mode === 'solo' ? '单人排位' : '未配置'
const healthType = (status: string) => status === 'ready' ? 'success' : status === 'failed' ? 'danger' : 'info'
const tierNames: Record<string, string> = { IRON: '坚韧黑铁', BRONZE: '英勇黄铜', SILVER: '不屈白银', GOLD: '荣耀黄金', PLATINUM: '华贵铂金', EMERALD: '流光翡翠', DIAMOND: '璀璨钻石', MASTER: '超凡大师', GRANDMASTER: '傲世宗师', CHALLENGER: '最强王者' }
const rankedQueue = computed(() => settings.value.ranked_mode === 'double_up' ? 'ranked_tft_double_up' : 'ranked_tft')
const rank = computed(() => history.value?.ranked)
const rankTitle = computed(() => {
  const status = history.value?.rank_status
  if (status === 'unranked') return '未定级'
  if (status === 'unavailable') return '段位获取失败'
  if (status === 'client_unavailable') return health.value?.lcu_available ? '等待段位数据' : '尚未连接游戏客户端'
  if (status !== 'ranked' || !rank.value?.tier || !tierNames[rank.value.tier.toUpperCase()]) return '暂无段位数据'
  const tier = rank.value.tier.toUpperCase()
  const division = ['IRON', 'BRONZE', 'SILVER', 'GOLD', 'PLATINUM', 'EMERALD', 'DIAMOND'].includes(tier) && rank.value.division ? ' ' + rank.value.division : ''
  return tierNames[tier] + division
})
const rankIcons = ref<Record<string, string | undefined>>({})
const rankIconBusy = ref(false)
const overlayURL = ref('')
const augmentOverlayURL = ref('')
const rankImage = computed(() => {
  if (history.value?.rank_status === 'unranked') return '/assets/tft/rank/unranked.svg'
  if (history.value?.rank_status !== 'ranked' || !rank.value?.tier) return ''
  return rankIcons.value[rank.value.tier.toLowerCase()] ?? ''
})
const averagePlace = computed(() => history.value?.batch?.current_batch_count ? history.value.batch.average_placement.toFixed(2) : '--')
const currentBatchPlacements = computed(() => history.value?.batch?.recent_matches ?? [])
const placementClass = (placement: number) => placement >= 1 && placement <= 6 ? 'placement-' + placement : 'placement-last'
const augmentLevelClass = (level?: string) => ({ kSilver: 'quality-silver', kGold: 'quality-gold', kPrismatic: 'quality-prismatic' } as Record<string, string>)[level ?? ''] ?? ''
const lastUpdated = computed(() => history.value?.updated_at ? new Date(history.value.updated_at).toLocaleString() : '尚无数据')

async function refreshHealth() {
  try {
    const [modules, snapshot, services] = await Promise.all([
      CoreService.GetModules(),
      TFTService.GetHealth(),
      GameServicesMonitorService.GetSnapshot().catch(() => null),
    ])
    moduleStatus.value = modules.find(item => item.name === 'tft')?.status ?? 'unavailable'
    health.value = snapshot
    gameServices.value = services
    if (!settingsLoaded.value) {
      const config = await TFTService.Config()
      settings.value = { ranked_mode: config.ranked_mode, max_games: config.max_games, batch_gap_min: config.batch_gap_min }
      settingsLoaded.value = true
    }
    // Refresh rank and match history once per module run, as soon as LCU is ready.
    // LCU discovery is asynchronous, so this also handles a client detected after startup.
    if (moduleStatus.value === 'running' && snapshot.lcu_available && !autoHistoryRefreshDone.value) {
      autoHistoryRefreshDone.value = true
      void loadHistory(true)
    }
  } catch (error) {
    ElMessage.error('读取 TFT 模块状态失败：' + String(error))
  }
}

async function refreshOverlayURL() {
  try {
    overlayURL.value = await SceneService.GetTFTBrowserSourceURL()
  } catch (error) {
    overlayURL.value = ''
    ElMessage.error('获取 TFT OBS 地址失败：' + String(error))
  }
}

async function refreshAugmentOverlayURL() {
  try {
    augmentOverlayURL.value = await SceneService.GetTFTAugmentBrowserSourceURL()
  } catch (error) {
    augmentOverlayURL.value = ''
    ElMessage.error('获取 TFT 海克斯展示地址失败：' + String(error))
  }
}

async function copyAugmentOverlayURL() {
  if (!augmentOverlayURL.value) return
  try {
    await navigator.clipboard.writeText(augmentOverlayURL.value)
    ElMessage.success('TFT 海克斯展示地址已复制')
  } catch (error) {
    ElMessage.error('复制海克斯展示地址失败：' + String(error))
  }
}

function previewAugmentOverlay() {
  if (augmentOverlayURL.value) window.open(augmentOverlayURL.value, '_blank', 'noopener')
}

async function copyOverlayURL() {
  if (!overlayURL.value) return
  try {
    await navigator.clipboard.writeText(overlayURL.value)
    ElMessage.success('TFT OBS 浏览器源地址已复制')
  } catch (error) {
    ElMessage.error('复制 OBS 地址失败：' + String(error))
  }
}

function previewOverlay() {
  if (overlayURL.value) window.open(overlayURL.value, '_blank', 'noopener')
}

async function loadRankIcons() {
  try {
    rankIcons.value = await TFTService.GetRankIcons()
    if (Object.keys(rankIcons.value).length === 0) await updateRankIcons(false)
  } catch {
    await updateRankIcons(false)
  }
}

async function updateRankIcons(showMessage = true) {
  if (rankIconBusy.value) return
  rankIconBusy.value = true
  try {
    rankIcons.value = await TFTService.UpdateRankIcons()
    rankImageFailed.value = false
    if (showMessage) ElMessage.success('TFT 段位图标已更新')
  } catch (error) {
    try { rankIcons.value = await TFTService.GetRankIcons() } catch { /* 保留已有图标 */ }
    if (showMessage) ElMessage.error('更新 TFT 段位图标失败：' + String(error))
  } finally {
    rankIconBusy.value = false
  }
}

async function loadHistory(refreshFirst = false) {
  if (historyBusy.value) return
  historyBusy.value = true
  try {
    history.value = refreshFirst
      ? await TFTService.RefreshHistory(settings.value.ranked_mode)
      : await TFTService.GetHistorySnapshot(settings.value.ranked_mode)
    rankImageFailed.value = false
    if (history.value?.warning) ElMessage.warning(history.value.warning)
  } catch (error) {
    ElMessage.error((refreshFirst ? '刷新' : '读取') + ' TFT 战绩失败：' + String(error))
  } finally {
    historyBusy.value = false
  }
}

async function pollHistorySnapshot() {
  if (moduleStatus.value !== 'running' || historyBusy.value) return
  const now = Date.now()
  if (now - lastHistorySnapshotPollAt < 5000) return
  lastHistorySnapshotPollAt = now
  try {
    const snapshot = await TFTService.GetHistorySnapshot(settings.value.ranked_mode) as TFTHistory
    if (snapshot.updated_at !== history.value?.updated_at || snapshot.rank_status !== history.value?.rank_status) {
      history.value = snapshot
      rankImageFailed.value = false
    }
  } catch {
    // 自动同步期间 LCU 可能短暂不可用；保留当前展示，下一轮继续检查。
  }
}

async function toggleModule() {
  if (busy.value) return
  busy.value = true
  try {
    if (moduleStatus.value === 'running') await CoreService.StopModule('tft')
    else await CoreService.StartModule('tft')
    await refreshHealth()
    ElMessage.success(moduleStatus.value === 'running' ? 'TFT 模块已启动' : 'TFT 模块已停止')
    if (moduleStatus.value !== 'running') autoHistoryRefreshDone.value = false
  } catch (error) {
    await refreshHealth()
    ElMessage.error('TFT 模块操作失败：' + String(error))
  } finally {
    busy.value = false
  }
}

async function saveSettings() {
  if (saving.value) return
  saving.value = true
  try {
    const saved = await TFTService.UpdateSettings(settings.value.ranked_mode, settings.value.max_games, settings.value.batch_gap_min)
    settings.value = { ranked_mode: saved.ranked_mode, max_games: saved.max_games, batch_gap_min: saved.batch_gap_min }
    await loadHistory(moduleStatus.value === 'running')
    ElMessage.success('TFT 战绩设置已保存')
  } catch (error) {
    ElMessage.error('保存 TFT 设置失败：' + String(error))
  } finally {
    saving.value = false
  }
}

async function startNewBatch() {
  if (!history.value || historyBusy.value) return
  try {
    await TFTService.StartNewBatch(settings.value.ranked_mode)
    await loadHistory()
    ElMessage.success('已开启新批次，Avg. Place 已从新批次重新统计')
  } catch (error) {
    ElMessage.error('开启新批次失败：' + String(error))
  }
}

let onCoreStatus: ((event: Event) => void) | undefined
let unsubscribeGameServices: (() => void) | undefined
let unsubscribeHealth: (() => void) | undefined
let unsubscribeHistory: (() => void) | undefined
let unsubscribeRecognitionAdded: (() => void) | undefined
let unsubscribeRecognitionCleared: (() => void) | undefined
onMounted(async () => {
  onCoreStatus = event => {
    const payload = (event as CustomEvent<{ modules?: Array<{ name: string; status: string }> }>).detail
    moduleStatus.value = payload.modules?.find(item => item.name === 'tft')?.status ?? moduleStatus.value
  }
  window.addEventListener('mylivehub:core-status', onCoreStatus)
  unsubscribeGameServices = Events.On('monitor:game-services', event => { gameServices.value = event.data as GameServicesSnapshot })
  unsubscribeHealth = Events.On('tft:health', event => { health.value = event.data as TFTHealth })
  unsubscribeHistory = Events.On('tft:history', event => {
    const snapshots = event.data as TFTHistory[]
    const updated = snapshots.find(item => item.mode === settings.value.ranked_mode)
    if (updated) { history.value = updated; rankImageFailed.value = false }
  })
  unsubscribeRecognitionAdded = Events.On('tft:recognition-added', event => {
    const record = event.data as TFTRecognition
    recognitionHistory.value = [record, ...recognitionHistory.value.filter(item => item.recognized_at !== record.recognized_at)].slice(0, 50)
  })
  unsubscribeRecognitionCleared = Events.On('tft:recognition-cleared', () => { recognitionHistory.value = [] })
  await refreshHealth()
  await loadRankIcons()
  await refreshOverlayURL()
  await refreshAugmentOverlayURL()
  await loadAugmentIndex()
  await loadCaptureSettings()
})
onUnmounted(() => {
  if (onCoreStatus) window.removeEventListener('mylivehub:core-status', onCoreStatus)
  unsubscribeGameServices?.()
  unsubscribeHealth?.()
  unsubscribeHistory?.()
  unsubscribeRecognitionAdded?.()
  unsubscribeRecognitionCleared?.()
})
</script>

<template>
  <section class="tft-page">
    <header class="page-heading">
      <div>
        <h2>云顶之弈</h2>
        <p>国服 TFT 段位、历史战绩、批次统计与海克斯资源。</p>
      </div>
      <el-button :type="moduleStatus === 'running' ? 'danger' : 'primary'" :loading="busy" :disabled="busy || ['starting', 'stopping'].includes(moduleStatus)" @click="toggleModule">
        {{ moduleStatus === 'running' ? '停止模块' : '启动模块' }}
      </el-button>
    </header>

    <el-card shadow="never" class="health-card">
      <div class="health-heading">
        <div><h3>模块状态</h3><p>模块生命周期：{{ statusLabels[moduleStatus] ?? moduleStatus }}</p></div>
        <el-tag :type="healthType(health?.status ?? 'unavailable')">{{ healthLabels[health?.status ?? 'unavailable'] ?? '状态未知' }}</el-tag>
      </div>
      <div v-if="health" class="health-grid">
        <div class="health-item"><span>LCU 连接</span><el-tag :type="health.lcu_available ? 'success' : 'warning'" size="small">{{ health.lcu_available ? '已连接' : '未连接' }}</el-tag></div>
        <div class="health-item"><span>TFT 游戏进程</span><el-tag :type="health.tft_process_running ? 'success' : 'info'" size="small">{{ health.tft_process_running ? '已启动' : '未启动' }}</el-tag></div>
        <div class="health-item"><span>TFT 游戏窗口</span><el-tag :type="health.tft_window_found ? 'success' : 'info'" size="small">{{ health.tft_window_found ? (health.tft_window_title || '已检测到') : '未检测到' }}</el-tag></div>
        <div class="health-item"><span>数据目录</span><el-tag :type="health.data_directory_ready ? 'success' : 'info'" size="small">{{ health.data_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
        <div class="health-item"><span>缓存目录</span><el-tag :type="health.cache_directory_ready ? 'success' : 'info'" size="small">{{ health.cache_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
      </div>
      <el-alert v-if="health?.lcu_message" :title="'LCU：' + health.lcu_message" :type="health.lcu_available ? 'success' : 'warning'" :closable="true" show-icon />
      <el-alert v-if="health?.tft_detection_error" :title="'TFT 检测：' + health.tft_detection_error" type="warning" :closable="false" show-icon />
      <el-alert v-if="health?.error" :title="health.error" type="error" :closable="false" show-icon />
    </el-card>

    <el-card shadow="never" class="settings-card">
      <div class="section-heading"><h3>战绩条设置</h3><el-button type="primary" :loading="saving" @click="saveSettings">保存设置</el-button></div>
      <div class="settings-grid">
        <label>统计模式
          <el-select v-model="settings.ranked_mode" :disabled="saving || historyBusy">
            <el-option label="单人排位" value="solo" />
            <el-option label="普通匹配" value="normal" />
            <el-option label="双人排位（双人作战）" value="double_up" />
          </el-select>
        </label>
        <label>战绩条显示局数
          <el-input-number v-model="settings.max_games" :min="1" :max="100" :disabled="saving" />
        </label>
        <label>自动批次间隔（分钟）
          <el-input-number v-model="settings.batch_gap_min" :min="1" :max="100000" :disabled="saving" />
        </label>
      </div>
      <div class="actions">
        <el-button type="primary" :loading="historyBusy" :disabled="moduleStatus !== 'running'" @click="loadHistory(true)">刷新战绩</el-button>
        <el-button :disabled="moduleStatus !== 'running' || !history || historyBusy" @click="startNewBatch">开启新批次</el-button>
        <span class="muted">数据更新：{{ lastUpdated }}</span>
      </div>
    </el-card>

    

    <el-card shadow="never" class="rank-card">
      <div class="section-heading"><h3>{{ settings.ranked_mode === 'normal' ? '单人排位段位（普通匹配参考）' : modeLabel(settings.ranked_mode) + '段位' }}</h3><div class="rank-actions"><span class="muted">{{ history?.source ? '历史来源：' + history.source.toUpperCase() : '等待段位数据' }}</span><el-button size="small" :loading="rankIconBusy" :disabled="rankIconBusy" @click="updateRankIcons()">更新段位图标</el-button></div></div>
      <div class="rank-content">
        <img v-if="rankImage && !rankImageFailed" class="rank-emblem" :src="rankImage" :alt="rankTitle" @error="rankImageFailed = true" />
        <div v-else class="rank-placeholder">?</div>
        <div class="rank-info">
          <strong>{{ rankTitle }}</strong>
          <template v-if="history?.rank_status === 'ranked'">
            <span v-if="rank?.fields?.includes('leaguePoints')">{{ rank.league_points ?? 0 }} 胜点</span>
          </template>
          <span v-else-if="history?.rank_status === 'unranked'">尚未完成本模式定级</span>
          <span v-else-if="history?.rank_status === 'unavailable'">段位接口请求失败，历史数据仍可独立刷新</span>
          <span v-else-if="history?.rank_status === 'client_unavailable'">启动并登录国服客户端后即可读取段位与战绩</span>
          <span v-else>尚未取得可确认的段位字段</span>
        </div>
      </div>
      <div v-if="currentBatchPlacements.length" class="batch-placement-list" aria-label="当前批次排名">
        <span v-for="(match, index) in currentBatchPlacements" :key="match.match_id || index" class="batch-placement" :class="placementClass(match.placement)">{{ match.placement }}</span>
      </div>
      <el-alert v-if="history?.rank_status === 'client_unavailable' && gameServices?.lcu?.message" :title="'LCU 连接诊断：' + gameServices.lcu.message" type="warning" :closable="false" show-icon />
      <el-alert v-if="history?.warning" :title="history.warning" type="warning" :closable="false" show-icon />
    </el-card>


    <div class="stats-grid">
      <el-card shadow="never" class="stat-card"><span>当前批次 Avg. Place</span><strong>{{ averagePlace }}</strong><small>基于当前批次 {{ history?.batch?.current_batch_count ?? 0 }} 场有效对局</small></el-card>
      <el-card shadow="never" class="stat-card"><span>当前批次对局</span><strong>{{ history?.batch?.current_batch_count ?? 0 }}</strong><small>自动间隔与手动边界共同决定</small></el-card>
    </div>


    <el-card shadow="never" class="augment-card">
      <div class="section-heading">
        <div>
          <h3>海克斯数据资源</h3>
          <p class="muted">从 CommunityDragon 获取当前 Set 的海克斯 ID、中文名称、别名、描述与图标，生成本地独立索引。</p>
        </div>
        <div class="rank-actions">
          <el-button type="primary" :loading="augmentBusy" :disabled="augmentBusy || augmentResetBusy" @click="updateAugmentIndex">检查并更新海克斯索引</el-button>
          <el-button type="danger" plain :loading="augmentResetBusy" :disabled="augmentBusy || augmentResetBusy" @click="resetAugmentIndex">重置海克斯索引</el-button>
        </div>
      </div>
      <div class="augment-summary">
        <div><span>当前 Set</span><strong>{{ augmentIndex?.set_number ? 'Set ' + augmentIndex.set_number : '未获取' }}</strong></div>
        <div><span>索引条目</span><strong>{{ augmentIndex?.augment_count ?? 0 }}</strong></div>
        <div><span>缺失图标</span><strong>{{ augmentIndex?.missing_asset_count ?? 0 }}</strong></div>
        <div><span>最后更新</span><strong>{{ augmentUpdatedAt }}</strong></div>
      </div>
      <div class="muted">重置操作会清空海克斯索引、卡片与截图缓存，不影响战绩历史、段位图标和模块设置。</div>
    </el-card>

    <el-card shadow="never" class="capture-card">
      <div class="section-heading">
        <div><h3>海克斯截图识别</h3><p class="muted">游戏中按 F1 冻结当前画面并框选海克斯区域，松开鼠标后自动截图、OCR 和匹配；再次按 F1 可取消框选。</p></div>
        <el-tag :type="moduleStatus === 'running' ? 'success' : 'info'">{{ moduleStatus === 'running' ? 'F1 已启用' : '启动 TFT 后启用 F1' }}</el-tag>
      </div>
      <p class="muted">无需提前设置选区或填写坐标。识别结果会保存在 TFT 专属目录，并显示在下方海克斯列表中。</p>
      <div class="recognition-result">
        <div class="section-heading">
          <strong>截图与识别记录（{{ recognitionHistory.length }}）</strong>
          <el-button type="danger" plain size="small" :disabled="!recognitionHistory.length" @click="clearRecognitionHistory">清空全部截图</el-button>
        </div>
        <div v-if="recognitionHistory.length" class="cards">
          <article v-for="(record, recordIndex) in recognitionHistory" :key="record.image_path" class="card">
            <div class="thumb">
              <img
                :src="record.items.find(item => item.recognized && item.icon_data_url)?.icon_data_url || record.thumbnail_data_url || ''"
                :alt="record.items.find(item => item.recognized)?.name || '海克斯截图'"
                @error="recognitionImageError($event, record)"
              >
            </div>
            <div class="info">
              <h2 v-if="record.items.some(item => item.recognized)">{{ record.items.find(item => item.recognized)?.name }}</h2>
              <p v-for="(item, itemIndex) in record.items" :key="record.recognized_at + '-' + itemIndex">
                {{ item.recognized ? item.name : '未匹配' }}｜OCR：{{ item.text }}（{{ Math.round(item.ocr_confidence * 100) }}%）
              </p>
              <p>{{ record.image_path.split(/[\\\\/]/).pop() }} · {{ new Date(record.recognized_at).toLocaleString() }} · Set {{ record.set_number }}</p>
              <p v-if="record.items.some(item => item.reason)" class="reason">
                {{ Array.from(new Set(record.items.filter(item => item.reason).map(item => item.reason))).join('；') }}
              </p>
              <details v-if="record.ocr_text" class="recognition-raw-text">
                <summary>查看完整 OCR 文本</summary>
                <pre>{{ record.ocr_text }}</pre>
              </details>
              <p v-if="record.error" class="recognition-error">{{ record.error }}</p>
            </div>
            <div class="actions">
              <el-button size="small" :disabled="recordIndex === 0" @click="moveRecognition(record, 'up')">上移</el-button>
              <el-button size="small" :disabled="recordIndex === recognitionHistory.length - 1" @click="moveRecognition(record, 'down')">下移</el-button>
              <el-button type="danger" size="small" @click="deleteRecognition(record)">删除</el-button>
            </div>
          </article>
        </div>
        <p v-else class="muted">尚无截图识别记录；游戏中按 F1 框选截图后，识别结果会显示在这里。</p>
      </div>
      <div v-if="!latestRecognition" class="muted">启动 TFT 模块后，在游戏中按 F1 即可冻结画面并框选识别。</div>
    </el-card>

    <el-card shadow="never" class="overlay-card">
      <div class="section-heading">
        <div><h3>战绩条展示页</h3><span class="muted">透明背景，可直接添加到 OBS 浏览器源；展示内容跟随上方已保存的统计模式和显示局数。</span></div>
        <div class="rank-actions">
          <el-button :disabled="!overlayURL" @click="previewOverlay">预览</el-button>
          <el-button type="primary" :disabled="!overlayURL" @click="copyOverlayURL">复制 OBS 地址</el-button>
        </div>
      </div>
      <el-input :model-value="overlayURL" readonly placeholder="正在获取本地浏览器源地址…" />
    </el-card>

    <el-card shadow="never" class="augment-overlay-card">
      <div class="section-heading">
        <div><h3>海克斯展示页</h3><span class="muted">透明背景 OBS 浏览器源；两列从左到右排列，新识别的海克斯从左下方继续出现，新增行时旧行向上移动。</span></div>
        <div class="rank-actions">
          <el-button :disabled="!augmentOverlayURL" @click="previewAugmentOverlay">预览</el-button>
          <el-button type="primary" :disabled="!augmentOverlayURL" @click="copyAugmentOverlayURL">复制 OBS 地址</el-button>
        </div>
      </div>
      <el-input :model-value="augmentOverlayURL" readonly placeholder="正在获取海克斯展示页地址…" />
    </el-card>

  </section>
</template>

<style scoped>
.tft-page{display:flex;flex-direction:column;gap:16px}.page-heading,.health-heading,.section-heading{display:flex;align-items:center;justify-content:space-between;gap:14px}.page-heading h2{margin:0;font-size:24px}.page-heading p,.health-heading p{margin:7px 0 0;color:var(--el-text-color-secondary);font-size:13px}.health-heading h3,.section-heading h3{margin:0;font-size:17px}.health-grid,.settings-grid,.stats-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px;margin-top:18px}.health-item{display:flex;align-items:center;justify-content:space-between;padding:11px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.health-item span,.muted,.settings-grid label,.stat-card span,.stat-card small{color:var(--el-text-color-secondary);font-size:12px}.settings-grid label{display:flex;flex-direction:column;gap:8px}.settings-grid :deep(.el-select),.settings-grid :deep(.el-input-number){width:100%}.actions{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-top:18px}.actions .muted{margin-left:auto}.rank-actions{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.rank-content{display:flex;align-items:center;gap:18px;padding:18px 4px}.rank-emblem{width:auto;height:auto;max-width:104px;max-height:104px;object-fit:contain;flex:none}.rank-placeholder{display:grid;place-items:center;width:104px;height:104px;flex:none;border:1px solid var(--el-border-color);border-radius:50%;font-size:32px;color:var(--el-text-color-secondary)}.rank-placeholder{display:grid;place-items:center;border:1px solid var(--el-border-color);border-radius:50%;font-size:32px;color:var(--el-text-color-secondary)}.rank-info{display:flex;flex-direction:column;gap:7px}.rank-info strong{font-size:22px}.rank-info span{font-size:13px;color:var(--el-text-color-secondary)}.batch-placement-list{display:grid;grid-template-columns:repeat(10,max-content);align-items:center;gap:7px;width:fit-content;max-width:100%;padding:0 4px 16px}.batch-placement{display:grid;place-items:center;min-width:28px;height:28px;padding:0 7px;border-radius:6px;font-size:13px;font-weight:700;font-variant-numeric:tabular-nums}.placement-1{color:#422006;background:linear-gradient(135deg,#fde047,#eab308)}.placement-2{color:#172554;background:linear-gradient(135deg,#bfdbfe,#3b82f6)}.placement-3{color:#fff;background:linear-gradient(135deg,#a16207,#713f12)}.placement-4,.placement-5{color:#fff;background:linear-gradient(135deg,#d1d5db,#6b7280)}.placement-6{color:#fff;background:linear-gradient(135deg,#8b5cf6,#5b21b6)}.placement-last{color:rgba(255,255,255,.5);background:linear-gradient(135deg,#374151,#111827)}.capture-preview-tools{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin:14px 0}.capture-preview{position:relative;width:100%;overflow:hidden;border:1px solid var(--el-border-color);border-radius:8px;cursor:crosshair;touch-action:none;user-select:none}.capture-preview img{display:block;width:100%;height:auto;pointer-events:none}.capture-selection{position:absolute;border:2px solid #22c55e;background:rgba(34,197,94,.16);box-sizing:border-box;pointer-events:none}.recognition-list{display:grid;grid-template-columns:repeat(auto-fit,minmax(260px,1fr));gap:10px;margin-top:12px}.recognition-item{display:flex;align-items:center;gap:12px;min-width:0;padding:10px 12px;border:1px solid var(--el-border-color);border-radius:9px;background:var(--el-fill-color-lighter);transition:border-color .18s,background .18s,box-shadow .18s}.recognition-icon{width:48px;height:48px;object-fit:contain;flex:none}.recognition-main{display:flex;flex-direction:column;gap:4px;min-width:0}.recognition-main strong{font-size:14px}.recognition-main span{font-size:12px;color:var(--el-text-color-secondary);overflow-wrap:anywhere}.recognition-main small{font-size:11px;color:var(--el-text-color-secondary)}.quality-silver{border-color:#b4b4b4!important;background-color:rgba(35,35,34,.94)!important;box-shadow:0 0 0 1px rgba(220,220,220,.12),0 2px 9px rgba(190,200,215,.18)}.quality-gold{border-color:#ffb700!important;background-color:rgba(50,37,5,.94)!important;box-shadow:0 0 0 1px rgba(255,183,0,.18),0 2px 12px rgba(255,183,0,.22)}.quality-prismatic{border:1px solid transparent!important;background:linear-gradient(var(--el-bg-color),var(--el-bg-color)) padding-box,linear-gradient(120deg,#8d68ff,#5ddcff,#f18cff,#ffd36a,#8d68ff) border-box!important;box-shadow:0 0 0 1px rgba(180,140,255,.22),0 2px 14px rgba(151,108,255,.24)}.recognition-result{margin-top:16px;padding-top:14px;border-top:1px solid var(--el-border-color-lighter)}.recognition-record-list{display:flex;flex-direction:column;gap:12px;margin-top:12px}.recognition-record{padding:12px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.recognition-record-actions{display:flex;align-items:center;gap:4px;flex-wrap:wrap}.recognition-record-content{display:flex;align-items:flex-start;gap:14px;margin-top:12px;min-width:0}.recognition-screenshot{display:block;width:220px;max-width:32%;height:auto;max-height:180px;object-fit:contain;flex:none;border:1px solid var(--el-border-color);border-radius:6px;background:var(--el-fill-color-light)}.recognition-record-details{flex:1;min-width:0}.recognition-file{margin:0 0 8px;color:var(--el-text-color-secondary);font-size:11px;overflow-wrap:anywhere}.recognition-unmatched{border-style:dashed;opacity:.82}.recognition-raw-text{margin-top:10px;color:var(--el-text-color-secondary);font-size:12px}.recognition-raw-text summary{cursor:pointer}.recognition-raw-text pre{max-height:180px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;padding:8px;border-radius:6px;background:var(--el-fill-color-light)}.recognition-error{color:var(--el-color-danger);font-size:12px;overflow-wrap:anywhere}@media(max-width:720px){.recognition-record-content{flex-direction:column}.recognition-screenshot{width:100%;max-width:100%;max-height:220px}}.recognition-record>.section-heading>div{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.augment-summary{display:grid;grid-template-columns:repeat(auto-fit,minmax(130px,1fr));gap:12px;margin:18px 0}.augment-summary>div{display:flex;flex-direction:column;gap:6px;padding:12px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.augment-summary span{font-size:12px;color:var(--el-text-color-secondary)}.augment-summary strong{font-size:14px;overflow-wrap:anywhere}.stats-grid{margin-top:0}.stat-card{display:flex;flex-direction:column;gap:8px}.stat-card strong{font-size:28px}

/* TFT 截图列表沿用 LOL Hex manager.html 的卡片结构与布局规则。 */
.cards{display:grid;grid-template-columns:minmax(0,1fr);gap:12px;align-items:stretch}
.card{display:grid;grid-template-columns:100px minmax(0,1fr) auto;align-content:start;align-items:center;gap:12px;padding:8px 10px;background:var(--el-bg-color);border:1px solid var(--el-border-color);border-radius:12px;transition:border-color .18s,background .18s,box-shadow .18s}
.thumb{box-sizing:border-box;width:100%;height:76px;min-width:0;min-height:0;background:transparent;border-radius:8px;display:flex;align-items:center;justify-content:center;overflow:hidden}
.thumb img{display:block;min-width:0;min-height:0;max-width:100%;max-height:100%;width:100%;height:100%;object-fit:contain}
.info{min-width:0}
.info h2{font-size:16px;margin:0 0 2px}
.info p{font-size:12px;color:var(--el-text-color-secondary);margin:1px 0;overflow-wrap:anywhere}
.info .reason{color:#e7b96e}
.actions{display:flex;gap:6px;flex-wrap:wrap;justify-content:flex-start;margin-top:0}
.recognition-raw-text{margin-top:6px;color:var(--el-text-color-secondary);font-size:12px}
.recognition-raw-text summary{cursor:pointer}
.recognition-raw-text pre{max-height:180px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;padding:8px;border-radius:6px;background:var(--el-fill-color-light)}
.recognition-error{color:var(--el-color-danger);font-size:12px;overflow-wrap:anywhere}
@media(max-width:900px){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:600px){.cards{grid-template-columns:1fr}.thumb{height:64px}.card{grid-template-columns:76px minmax(0,1fr)}.actions{grid-column:1/-1;justify-content:flex-end}}
</style>
