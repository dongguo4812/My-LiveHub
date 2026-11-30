<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { runTFTDiagnostic, type TFTDiagnosticReport } from '../services/tftDiagnostic'

interface TFTDiagnosticQueueMetadata {
  queue_id: string
  available: boolean
  http_status?: number
  name?: string
  description?: string
  queue_type?: string
  game_mode?: string
  availability?: string
}
interface TFTDiagnosticMatchExtra {
  match_ref: string
  placement?: number
  game_start_ms?: number
  duration_ms?: number
  queue_id?: string
  game_type?: string
  game_version?: string
  set_name?: string
}
interface TFTDiagnosticHistory {
  available: boolean
  http_status?: number
  record_count: number
  valid_placements: number
  unknown_placements: number
  matches?: TFTDiagnosticMatchExtra[]
  fields?: string[]
  next_page_count?: number
  next_page_matches?: TFTDiagnosticMatchExtra[]
  unique_record_count?: number
  duplicate_ids?: number
  pagination_checked?: boolean
  pagination_message?: string
}
type TFTDiagnosticExtendedReport = Omit<NonNullable<TFTDiagnosticReport>, 'lcu_history' | 'sgp_history'> & {
  lcu_history: TFTDiagnosticHistory
  sgp_history: TFTDiagnosticHistory
  queue_metadata?: TFTDiagnosticQueueMetadata[]
}
const report = ref<TFTDiagnosticExtendedReport | null>(null)
const extendedReport = computed(() => report.value)
const running = ref(false)
const error = ref('')

const statusLabels: Record<string, string> = {
  success: '成功',
  failed: '失败',
  warning: '警告',
  partial: '部分完成',
}
const statusTypes: Record<string, 'success' | 'danger' | 'warning' | 'info'> = {
  success: 'success',
  failed: 'danger',
  warning: 'warning',
  partial: 'warning',
}
const statusLabel = (status: string) => statusLabels[status] ?? status
const statusType = (status: string) => statusTypes[status] ?? 'info'
const overallLabel = computed(() => report.value ? statusLabel(report.value.overall) : '尚未检测')
const totalMatches = computed(() => (report.value?.lcu_history.record_count ?? 0) + (report.value?.sgp_history.record_count ?? 0))

async function startDiagnostic() {
  if (running.value) return
  running.value = true
  error.value = ''
  report.value = null
  try {
    const result = await runTFTDiagnostic() as TFTDiagnosticExtendedReport
    report.value = result
    if (result.overall === 'success') ElMessage.success('TFT 数据接口检测完成')
    else ElMessage.warning('检测已结束，请查看各项接口状态')
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
    ElMessage.error('TFT 诊断执行失败')
  } finally {
    running.value = false
  }
}

function exportReport() {
  if (!report.value) return
  const payload = JSON.stringify(report.value, null, 2)
  const blob = new Blob([payload], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = `tft-diagnostic-${new Date().toISOString().replace(/[:.]/g, '-')}.json`
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  URL.revokeObjectURL(url)
}
</script>

<template>
  <section class="tft-diagnostic-page">
    <header class="page-heading">
      <div>
        <h2>云顶之弈数据诊断</h2>
        <p>只读检测国服 LCU、TFT 排位、对局历史和 SGP 历史接口，不启动或修改英雄联盟客户端。</p>
      </div>
      <div class="actions">
        <el-button type="primary" :loading="running" @click="startDiagnostic">开始检测</el-button>
        <el-button :disabled="!report || running" @click="exportReport">导出脱敏 JSON</el-button>
      </div>
    </header>

    <el-alert
      title="隐私保护：Token、Cookie、Authorization、完整 PUUID、召唤师名称和原始响应不会写入导出文件。导出只包含接口状态、字段结构及脱敏后的对局样本。"
      type="info"
      :closable="false"
      show-icon
    />

    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />

    <el-card v-if="report" shadow="never" class="report-card">
      <div class="report-heading">
        <div>
          <h3>本次检测结果</h3>
          <small>检测时间：{{ report.generated_at }} · 账号标识：{{ report.account_alias || '未获取' }}</small>
        </div>
        <el-tag :type="statusType(report.overall)">{{ overallLabel }}</el-tag>
      </div>
      <div class="summary-grid">
        <div><span>LCU 对局</span><strong>{{ report.lcu_history.record_count }}</strong></div>
        <div><span>SGP 对局</span><strong>{{ report.sgp_history.record_count }}</strong></div>
        <div><span>有效名次</span><strong>{{ report.lcu_history.valid_placements + report.sgp_history.valid_placements }}</strong></div>
        <div><span>已检查记录</span><strong>{{ totalMatches }}</strong></div>
      </div>

      <h3 class="section-title">接口检测</h3>
      <el-table :data="report.stages" size="small" stripe>
        <el-table-column prop="title" label="检测项目" min-width="150" />
        <el-table-column label="状态" width="92">
          <template #default="{ row }"><el-tag size="small" :type="statusType(row.status)">{{ statusLabel(row.status) }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="http_status" label="HTTP" width="76">
          <template #default="{ row }">{{ row.http_status || '—' }}</template>
        </el-table-column>
        <el-table-column prop="record_count" label="记录数" width="78">
          <template #default="{ row }">{{ row.record_count || '—' }}</template>
        </el-table-column>
        <el-table-column prop="message" label="说明" min-width="260" />
        <el-table-column label="字段结构" min-width="220">
          <template #default="{ row }">{{ row.fields?.join(', ') || '—' }}</template>
        </el-table-column>
      </el-table>

      <h3 class="section-title">TFT 排位队列</h3>
      <el-empty v-if="!report.ranked_queues?.length" description="未检测到 TFT 排位队列" :image-size="54" />
      <el-table v-else :data="report.ranked_queues" size="small">
        <el-table-column prop="queue_type" label="队列" min-width="180" />
        <el-table-column prop="tier" label="段位" />
        <el-table-column prop="division" label="级别" />
        <el-table-column prop="league_points" label="LP" />
        <el-table-column prop="wins" label="胜场" />
        <el-table-column prop="losses" label="负场" />
        <el-table-column label="来源" min-width="110"><template #default="{ row }">{{ row.sources?.join(', ') || '—' }}</template></el-table-column>
        <el-table-column label="字段" min-width="140"><template #default="{ row }">{{ row.fields?.join(', ') || '—' }}</template></el-table-column>
      </el-table>

      <h3 class="section-title">历史队列类型核验</h3>
      <el-empty v-if="!extendedReport?.queue_metadata?.length" description="未取得本机队列目录信息" :image-size="48" />
      <el-table v-else :data="extendedReport.queue_metadata" size="small">
        <el-table-column prop="queue_id" label="Queue ID" width="100" />
        <el-table-column label="查询状态" width="100"><template #default="{ row }"><el-tag size="small" :type="row.available ? 'success' : 'warning'">{{ row.available ? '已识别' : '未知/旧队列' }}</el-tag></template></el-table-column>
        <el-table-column prop="name" label="名称" min-width="140" />
        <el-table-column prop="queue_type" label="Queue Type" min-width="150" />
        <el-table-column prop="game_mode" label="Game Mode" min-width="110" />
        <el-table-column prop="description" label="说明" min-width="180" />
        <el-table-column prop="http_status" label="HTTP" width="76" />
      </el-table>

      <h3 class="section-title">LCU 与 SGP 对照</h3>
      <p class="comparison-note">比较 LCU 最近返回的最多 20 场与 SGP 已检查的最多 40 场（包含第二页）；没有共同对局 ID 的记录不会进行猜测匹配。</p>
      <el-alert v-if="!report.comparison?.compared" title="当前没有同时取得两种来源的对局记录，暂时无法交叉对照。" type="info" :closable="false" />
      <div v-else class="summary-grid comparison-grid">
        <div><span>相同对局</span><strong>{{ report.comparison.matched }}</strong></div>
        <div><span>仅 LCU 返回</span><strong>{{ report.comparison.lcu_only }}</strong></div>
        <div><span>仅 SGP 返回</span><strong>{{ report.comparison.sgp_only }}</strong></div>
        <div><span>名次不一致</span><strong>{{ report.comparison.placement_mismatch }}</strong></div>
        <div><span>时间差超过 60 秒</span><strong>{{ report.comparison.timestamp_mismatch }}</strong></div>
      </div>

      <h3 class="section-title">对局历史结构</h3>
      <div class="history-grid">
        <div class="history-panel">
          <h4>LCU 历史</h4>
          <p>HTTP {{ report.lcu_history.http_status || '—' }} · {{ report.lcu_history.record_count }} 场 · 有效名次 {{ report.lcu_history.valid_placements }} 场 · 未匹配/无效 {{ report.lcu_history.unknown_placements }} 场</p>
          <small>字段：{{ report.lcu_history.fields?.join(', ') || '无' }}</small>
          <el-table v-if="report.lcu_history.matches?.length" :data="report.lcu_history.matches" size="small" max-height="250">
            <el-table-column prop="match_ref" label="脱敏对局" width="112" />
            <el-table-column prop="placement" label="名次" width="60" />
            <el-table-column prop="game_start_ms" label="开始时间戳(ms)" min-width="140" />
            <el-table-column prop="duration_ms" label="时长(ms)" width="100" />
            <el-table-column prop="queue_id" label="队列" width="80" />
            <el-table-column prop="game_type" label="游戏类型" min-width="110" />
            <el-table-column prop="game_version" label="版本" min-width="100" />
            <el-table-column prop="set_name" label="赛季" min-width="100" />
          </el-table>
        </div>
        <div class="history-panel">
          <h4>SGP 历史</h4>
          <p>HTTP {{ report.sgp_history.http_status || '—' }} · {{ report.sgp_history.record_count }} 场 · 有效名次 {{ report.sgp_history.valid_placements }} 场 · 未匹配/无效 {{ report.sgp_history.unknown_placements }} 场</p>
          <small>第二页检测：{{ report.sgp_history.pagination_message || (report.sgp_history.pagination_checked ? "已检查" : "未执行") }} · 第二页记录：{{ report.sgp_history.next_page_count || 0 }} 场 · 跨页重复 ID：{{ report.sgp_history.duplicate_ids || 0 }}</small>
          <small>字段：{{ report.sgp_history.fields?.join(', ') || '无' }}</small>
          <el-table v-if="report.sgp_history.matches?.length" :data="report.sgp_history.matches" size="small" max-height="250">
            <el-table-column prop="match_ref" label="脱敏对局" width="112" />
            <el-table-column prop="placement" label="名次" width="60" />
            <el-table-column prop="game_start_ms" label="开始时间戳(ms)" min-width="140" />
            <el-table-column prop="duration_ms" label="时长(ms)" width="100" />
            <el-table-column prop="queue_id" label="队列" width="80" />
            <el-table-column prop="game_type" label="游戏类型" min-width="110" />
            <el-table-column prop="game_version" label="版本" min-width="100" />
            <el-table-column prop="set_name" label="赛季" min-width="100" />
          </el-table>
          <h4 v-if="extendedReport?.sgp_history.next_page_matches?.length">SGP 第二页样本</h4>
          <el-table v-if="extendedReport?.sgp_history.next_page_matches?.length" :data="extendedReport.sgp_history.next_page_matches" size="small" max-height="220">
            <el-table-column prop="match_ref" label="脱敏对局" width="112" />
            <el-table-column prop="placement" label="名次" width="60" />
            <el-table-column prop="game_start_ms" label="开始时间戳(ms)" min-width="140" />
            <el-table-column prop="queue_id" label="队列" width="80" />
            <el-table-column prop="game_type" label="游戏类型" min-width="110" />
            <el-table-column prop="set_name" label="赛季" min-width="100" />
          </el-table>
        </div>
      </div>
    </el-card>

    <el-empty v-else-if="!running" description="请先启动并登录国服英雄联盟客户端，再点击“开始检测”。" />
  </section>
</template>

<style scoped>
.tft-diagnostic-page{display:flex;flex-direction:column;gap:18px;min-height:100%;overflow:auto}
.page-heading{display:flex;align-items:center;justify-content:space-between;gap:16px;flex-wrap:wrap}
.page-heading h2{margin:0;font-size:24px}
.page-heading p{margin:9px 0 0;color:var(--el-text-color-secondary);line-height:1.6}
.actions{display:flex;gap:8px;flex-wrap:wrap}
.report-card{min-width:0}
.report-heading{display:flex;justify-content:space-between;align-items:center;gap:12px}
.report-heading h3{margin:0 0 7px;font-size:18px}
.report-heading small,.history-panel small{color:var(--el-text-color-secondary);line-height:1.7;overflow-wrap:anywhere}
.summary-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin:20px 0}
.summary-grid>div{display:flex;flex-direction:column;gap:7px;padding:14px;border:1px solid var(--el-border-color);border-radius:8px}
.summary-grid span{color:var(--el-text-color-secondary);font-size:12px}
.summary-grid strong{font-size:23px;font-variant-numeric:tabular-nums}
.section-title{margin:22px 0 12px;font-size:15px}
.comparison-note{margin:-5px 0 10px;color:var(--el-text-color-secondary);font-size:12px}.history-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}
.history-panel{min-width:0;padding:14px;border:1px solid var(--el-border-color);border-radius:8px}
.history-panel h4{margin:0 0 8px}
.history-panel p{color:var(--el-text-color-secondary);font-size:12px;line-height:1.6}
.history-panel small{display:block;margin-bottom:8px}
@media(max-width:1100px){.history-grid{grid-template-columns:1fr}}
@media(max-width:720px){.summary-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
</style>
