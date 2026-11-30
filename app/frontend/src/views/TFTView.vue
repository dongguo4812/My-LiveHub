<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as CoreService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/coreservice.js'
import * as TFTService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/games/tft/tftservice.js'
import * as TFTDiagnosticService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/games/tft/tftdiagnosticservice.js'

type TFTHealth = {
  status: string
  ranked_mode: string
  data_directory_ready: boolean
  cache_directory_ready: boolean
  log_directory_ready: boolean
  error?: string
}
type TFTSettings = { ranked_mode: string; max_games: number; batch_gap_min: number }
type TFTRank = { queue_type?: string; tier?: string; division?: string; league_points?: number; wins?: number; losses?: number; fields?: string[] }
type TFTMatch = { match_id: string; placement: number; game_start_ms: number; duration_ms: number; queue_id: string; game_version?: string; set_name?: string; augments?: string[] }
type TFTBatch = { average_placement: number; current_batch_count: number; total_match_count: number; current_batch_started_at: number; manual_boundary_ms: number; recent_matches: TFTMatch[]; max_games: number; batch_gap_min: number }
type TFTHistory = { mode: string; rank_status: string; source: string; updated_at: string; ranked: TFTRank; matches: TFTMatch[]; warning?: string; batch: TFTBatch }
type TFTAugment = { api_name: string; name: string; description: string; icon: string }
type TFTAugmentManifest = { set_number: number; set_names: string[]; augment_count: number; augments: TFTAugment[] }
type TFTDiagnosticStage = { key: string; title: string; status: string; message: string; http_status?: number; record_count?: number }
type TFTDiagnosticReport = { generated_at: string; overall: string; stages: TFTDiagnosticStage[]; client_region?: { region?: string; locale?: string }; queue_catalog?: { status: string; http_status?: number; message?: string } }

const health = ref<TFTHealth | null>(null)
const settings = ref<TFTSettings>({ ranked_mode: 'solo', max_games: 5, batch_gap_min: 100000 })
const moduleStatus = ref('stopped')
const history = ref<TFTHistory | null>(null)
const augmentMap = ref<Record<string, TFTAugment>>({})
const busy = ref(false)
const historyBusy = ref(false)
const saving = ref(false)
const diagnosticBusy = ref(false)
const diagnosticReport = ref<TFTDiagnosticReport | null>(null)
const settingsLoaded = ref(false)
const rankImageFailed = ref(false)
const statusLabels: Record<string, string> = { registered: '待启动', starting: '启动中', running: '运行中', stopping: '停止中', stopped: '已停止', failed: '启动失败' }
const healthLabels: Record<string, string> = { ready: '运行环境就绪', stopped: '已停止', starting: '初始化中', stopping: '停止中', failed: '初始化失败', unavailable: '不可用' }
const modeLabel = (mode: string) => mode === 'double_up' ? '双人排位' : mode === 'solo' ? '单人排位' : '未配置'
const healthType = (status: string) => status === 'ready' ? 'success' : status === 'failed' ? 'danger' : 'info'
const tierNames: Record<string, string> = { IRON: '坚韧黑铁', BRONZE: '英勇黄铜', SILVER: '不屈白银', GOLD: '荣耀黄金', PLATINUM: '华贵铂金', EMERALD: '流光翡翠', DIAMOND: '璀璨钻石', MASTER: '超凡大师', GRANDMASTER: '傲世宗师', CHALLENGER: '最强王者' }
const rankedQueue = computed(() => settings.value.ranked_mode === 'double_up' ? 'ranked_tft_double_up' : 'ranked_tft')
const rank = computed(() => history.value?.ranked)
const rankTitle = computed(() => {
  const status = history.value?.rank_status
  if (status === 'unranked') return '未定级'
  if (status === 'unavailable') return '段位获取失败'
  if (status === 'client_unavailable') return '尚未连接游戏客户端'
  if (status !== 'ranked' || !rank.value?.tier || !tierNames[rank.value.tier.toUpperCase()]) return '暂无段位数据'
  const tier = rank.value.tier.toUpperCase()
  const division = ['IRON', 'BRONZE', 'SILVER', 'GOLD', 'PLATINUM', 'EMERALD', 'DIAMOND'].includes(tier) && rank.value.division ? ' ' + rank.value.division : ''
  return tierNames[tier] + division
})
const rankImage = computed(() => {
  if (history.value?.rank_status === 'unranked') return '/assets/tft/rank/unranked.svg'
  if (history.value?.rank_status !== 'ranked' || !rank.value?.tier) return ''
  return '/assets/tft/rank/' + rankedQueue.value + '/' + rank.value.tier.toLowerCase() + '.png'
})
const recentMatches = computed(() => history.value?.batch?.recent_matches ?? [])
const averagePlace = computed(() => history.value?.batch?.current_batch_count ? history.value.batch.average_placement.toFixed(2) : '--')
const lastUpdated = computed(() => history.value?.updated_at ? new Date(history.value.updated_at).toLocaleString() : '尚无数据')

async function refreshHealth() {
  try {
    const [modules, snapshot] = await Promise.all([CoreService.GetModules(), TFTService.GetHealth()])
    moduleStatus.value = modules.find(item => item.name === 'tft')?.status ?? 'unavailable'
    health.value = snapshot
    if (!settingsLoaded.value) {
      const config = await TFTService.Config()
      settings.value = { ranked_mode: config.ranked_mode, max_games: config.max_games, batch_gap_min: config.batch_gap_min }
      settingsLoaded.value = true
    }
  } catch (error) {
    ElMessage.error('读取 TFT 模块状态失败：' + String(error))
  }
}

async function loadAugments() {
  try {
    const response = await fetch('/assets/tft/augments/manifest.json')
    if (!response.ok) return
    const manifest = await response.json() as TFTAugmentManifest
    const mapped: Record<string, TFTAugment> = {}
    for (const augment of manifest.augments ?? []) mapped[augment.api_name] = augment
    augmentMap.value = mapped
  } catch {
    augmentMap.value = {}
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

async function toggleModule() {
  if (busy.value) return
  busy.value = true
  try {
    if (moduleStatus.value === 'running') await CoreService.StopModule('tft')
    else await CoreService.StartModule('tft')
    await refreshHealth()
    ElMessage.success(moduleStatus.value === 'running' ? 'TFT 模块已启动' : 'TFT 模块已停止')
    if (moduleStatus.value === 'running') await loadHistory()
  } catch (error) {
    await refreshHealth()
    ElMessage.error('TFT 模块操作失败：' + String(error))
  } finally {
    busy.value = false
  }
}

const diagnosticStatusType = (status: string) => status === 'success' ? 'success' : status === 'warning' || status === 'partial' ? 'warning' : status === 'failed' ? 'danger' : 'info'
const diagnosticStatusLabel = (status: string) => status === 'success' ? '成功' : status === 'warning' ? '需核验' : status === 'failed' ? '失败' : status === 'partial' ? '部分成功' : status

async function runDiagnostic() {
  if (diagnosticBusy.value) return
  diagnosticBusy.value = true
  try {
    const report = await TFTDiagnosticService.RunTFTDiagnostic() as TFTDiagnosticReport
    diagnosticReport.value = report
    const timestamp = new Date(report.generated_at || Date.now()).toISOString().replace(/[:.]/g, '-')
    const blob = new Blob([JSON.stringify(report, null, 2)], { type: 'application/json;charset=utf-8' })
    const objectURL = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = objectURL
    link.download = 'tft-diagnostic-' + timestamp + '.json'
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(objectURL), 1000)
    ElMessage.success('诊断报告已导出；请检查报告后上传到仓库 docs 目录')
  } catch (error) {
    ElMessage.error('生成 TFT 诊断报告失败：' + String(error))
  } finally {
    diagnosticBusy.value = false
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
    ElMessage.success('已开启新批次，Avg. Place 和最近对局已从新批次重新统计')
  } catch (error) {
    ElMessage.error('开启新批次失败：' + String(error))
  }
}

function augmentName(id: string) { return augmentMap.value[id]?.name ?? id }
function augmentIcon(id: string) {
  const icon = augmentMap.value[id]?.icon
  return icon ? '/assets/tft/' + icon : ''
}
function formatMatchTime(timestamp: number) { return timestamp > 0 ? new Date(timestamp).toLocaleString() : '时间未知' }
function placementLabel(placement: number) { return placement > 0 ? '第 ' + placement + ' 名' : '名次未知' }
let timer: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  await Promise.all([refreshHealth(), loadAugments()])
  if (moduleStatus.value === 'running') await loadHistory()
  timer = setInterval(() => void refreshHealth(), 5000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })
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
        <div class="health-item"><span>数据目录</span><el-tag :type="health.data_directory_ready ? 'success' : 'info'" size="small">{{ health.data_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
        <div class="health-item"><span>缓存目录</span><el-tag :type="health.cache_directory_ready ? 'success' : 'info'" size="small">{{ health.cache_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
        <div class="health-item"><span>日志目录</span><el-tag :type="health.log_directory_ready ? 'success' : 'info'" size="small">{{ health.log_directory_ready ? '就绪' : '未就绪' }}</el-tag></div>
      </div>
      <el-alert v-if="health?.error" :title="health.error" type="error" :closable="false" show-icon />
    </el-card>

    <el-card shadow="never" class="diagnostic-card">
      <div class="section-heading">
        <div><h3>国服数据诊断</h3><span class="muted">检查客户端区域、段位原始字段、目标队列和历史数据接口</span></div>
        <el-button type="primary" :loading="diagnosticBusy" :disabled="moduleStatus !== 'running'" @click="runDiagnostic">运行诊断并导出 JSON</el-button>
      </div>
      <div v-if="diagnosticReport" class="diagnostic-result">
        <div class="diagnostic-summary">
          <el-tag :type="diagnosticStatusType(diagnosticReport.overall)">{{ diagnosticReport.overall === 'success' ? '诊断完整' : diagnosticReport.overall === 'partial' ? '部分成功' : '诊断失败' }}</el-tag>
          <span v-if="diagnosticReport.client_region?.region || diagnosticReport.client_region?.locale" class="muted">客户端区域：{{ diagnosticReport.client_region?.region || '未知' }} · 语言：{{ diagnosticReport.client_region?.locale || '未知' }}</span>
          <span v-if="diagnosticReport.queue_catalog" class="muted">队列目录：{{ diagnosticReport.queue_catalog.status }} · HTTP {{ diagnosticReport.queue_catalog.http_status ?? '--' }}</span>
        </div>
        <div class="diagnostic-stages">
          <div v-for="stage in diagnosticReport.stages" :key="stage.key" class="diagnostic-stage">
            <div><strong>{{ stage.title }}</strong><span>{{ stage.message }}</span></div>
            <el-tag size="small" :type="diagnosticStatusType(stage.status)">{{ diagnosticStatusLabel(stage.status) }}</el-tag>
          </div>
        </div>
      </div>
      <p v-else class="muted diagnostic-hint">启动 TFT 模块并登录国服客户端后，可生成脱敏诊断 JSON；账号标识、PUUID 和访问令牌不会导出。</p>
    </el-card>

    <el-card shadow="never" class="settings-card">
      <div class="section-heading"><h3>战绩条设置</h3><el-button type="primary" :loading="saving" @click="saveSettings">保存设置</el-button></div>
      <div class="settings-grid">
        <label>统计模式
          <el-select v-model="settings.ranked_mode" :disabled="saving || historyBusy">
            <el-option label="单人排位（自然之力匹配 + 排位）" value="solo" />
            <el-option label="双人排位（双人作战）" value="double_up" />
          </el-select>
        </label>
        <label>最近对局数量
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
      <div class="section-heading"><h3>{{ modeLabel(settings.ranked_mode) }}段位</h3><span class="muted">{{ history?.source ? '历史来源：' + history.source.toUpperCase() : '等待段位数据' }}</span></div>
      <div class="rank-content">
        <img v-if="rankImage && !rankImageFailed" class="rank-emblem" :src="rankImage" :alt="rankTitle" @error="rankImageFailed = true" />
        <div v-else class="rank-placeholder">?</div>
        <div class="rank-info">
          <strong>{{ rankTitle }}</strong>
          <template v-if="history?.rank_status === 'ranked'">
            <span v-if="rank?.fields?.includes('leaguePoints')">{{ rank.league_points }} LP</span>
            <span v-if="rank?.fields?.includes('wins') || rank?.fields?.includes('losses')">胜 {{ rank?.fields?.includes('wins') ? rank.wins : '--' }} · 负 {{ rank?.fields?.includes('losses') ? rank.losses : '--' }}</span>
          </template>
          <span v-else-if="history?.rank_status === 'unranked'">尚未完成本模式定级</span>
          <span v-else-if="history?.rank_status === 'unavailable'">段位接口请求失败，历史数据仍可独立刷新</span>
          <span v-else-if="history?.rank_status === 'client_unavailable'">启动并登录国服客户端后即可读取段位与战绩</span>
          <span v-else>尚未取得可确认的段位字段</span>
        </div>
      </div>
      <el-alert v-if="history?.warning" :title="history.warning" type="warning" :closable="false" show-icon />
    </el-card>

    <div class="stats-grid">
      <el-card shadow="never" class="stat-card"><span>当前批次 Avg. Place</span><strong>{{ averagePlace }}</strong><small>基于当前批次 {{ history?.batch?.current_batch_count ?? 0 }} 场有效对局</small></el-card>
      <el-card shadow="never" class="stat-card"><span>当前批次对局</span><strong>{{ history?.batch?.current_batch_count ?? 0 }}</strong><small>自动间隔与手动边界共同决定</small></el-card>
      <el-card shadow="never" class="stat-card"><span>历史有效对局</span><strong>{{ history?.batch?.total_match_count ?? history?.matches?.length ?? 0 }}</strong><small>开启新批次不会删除历史</small></el-card>
    </div>

    <el-card shadow="never" class="matches-card">
      <div class="section-heading"><h3>最近对局</h3><span class="muted">显示当前批次最近 {{ settings.max_games }} 场</span></div>
      <div v-if="recentMatches.length" class="match-list">
        <article v-for="match in recentMatches" :key="match.match_id" class="match-row">
          <div class="placement" :class="'place-' + match.placement">{{ placementLabel(match.placement) }}</div>
          <div class="match-main">
            <strong>{{ formatMatchTime(match.game_start_ms) }}</strong>
            <span>{{ match.set_name || '云顶之弈' }} · {{ match.game_version || '版本未知' }}</span>
            <div v-if="match.augments?.length" class="augment-list">
              <div v-for="augment in match.augments" :key="augment" class="augment-item" :title="augmentName(augment)">
                <img v-if="augmentIcon(augment)" :src="augmentIcon(augment)" :alt="augmentName(augment)" />
                <span>{{ augmentName(augment) }}</span>
              </div>
            </div>
          </div>
        </article>
      </div>
      <el-empty v-else :description="moduleStatus === 'running' ? '当前批次暂无有效对局，请刷新战绩' : '启动 TFT 模块后可读取国服战绩'" />
    </el-card>
  </section>
</template>

<style scoped>
.tft-page{display:flex;flex-direction:column;gap:16px}.page-heading,.health-heading,.section-heading{display:flex;align-items:center;justify-content:space-between;gap:14px}.page-heading h2{margin:0;font-size:24px}.page-heading p,.health-heading p{margin:7px 0 0;color:var(--el-text-color-secondary);font-size:13px}.health-heading h3,.section-heading h3{margin:0;font-size:17px}.health-grid,.settings-grid,.stats-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px;margin-top:18px}.diagnostic-result{margin-top:16px}.diagnostic-summary{display:flex;align-items:center;gap:12px;flex-wrap:wrap}.diagnostic-stages{display:flex;flex-direction:column;gap:8px;margin-top:12px}.diagnostic-stage{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:10px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.diagnostic-stage>div{display:flex;flex-direction:column;gap:4px;min-width:0}.diagnostic-stage strong{font-size:13px}.diagnostic-stage span,.diagnostic-hint{font-size:12px;color:var(--el-text-color-secondary)}.diagnostic-hint{margin:12px 0 0}.health-item{display:flex;align-items:center;justify-content:space-between;padding:11px;border:1px solid var(--el-border-color-lighter);border-radius:8px}.health-item span,.muted,.settings-grid label,.stat-card span,.stat-card small{color:var(--el-text-color-secondary);font-size:12px}.settings-grid label{display:flex;flex-direction:column;gap:8px}.settings-grid :deep(.el-select),.settings-grid :deep(.el-input-number){width:100%}.actions{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-top:18px}.actions .muted{margin-left:auto}.rank-content{display:flex;align-items:center;gap:18px;padding:18px 4px}.rank-emblem,.rank-placeholder{width:104px;height:104px;object-fit:contain;flex:none}.rank-placeholder{display:grid;place-items:center;border:1px solid var(--el-border-color);border-radius:50%;font-size:32px;color:var(--el-text-color-secondary)}.rank-info{display:flex;flex-direction:column;gap:7px}.rank-info strong{font-size:22px}.rank-info span{font-size:13px;color:var(--el-text-color-secondary)}.stats-grid{margin-top:0}.stat-card{display:flex;flex-direction:column;gap:8px}.stat-card strong{font-size:28px}.match-list{display:flex;flex-direction:column;gap:10px;margin-top:16px}.match-row{display:flex;align-items:flex-start;gap:14px;padding:14px;border:1px solid var(--el-border-color-lighter);border-radius:9px}.placement{min-width:76px;padding:8px 6px;text-align:center;border-radius:6px;background:var(--el-fill-color);font-weight:700}.place-1{color:#c99a26}.place-2,.place-3{color:#8794a8}.match-main{display:flex;flex-direction:column;gap:5px;min-width:0}.match-main strong{font-size:13px}.match-main>span{font-size:12px;color:var(--el-text-color-secondary)}.augment-list{display:flex;gap:8px;flex-wrap:wrap;margin-top:7px}.augment-item{display:flex;align-items:center;gap:5px;max-width:210px;padding:4px 7px;border-radius:6px;background:var(--el-fill-color-light);font-size:11px}.augment-item img{width:24px;height:24px;object-fit:cover;border-radius:4px}.augment-item span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
</style>
