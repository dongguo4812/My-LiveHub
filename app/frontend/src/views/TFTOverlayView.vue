<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'

type TFTMatch = { match_id: string; placement: number; game_start_ms: number }
type TFTRank = { tier?: string; division?: string; league_points?: number; provisional_games_remaining?: number; fields?: string[] }
type TFTBatch = { average_placement: number; current_batch_count: number; recent_matches: TFTMatch[] }
type TFTHistory = { mode: string; rank_status: string; ranked: TFTRank; batch: TFTBatch }
type TFTOverlayPayload = { mode: string; max_games: number; account_id: string; history: TFTHistory }

const route = useRoute()
const contentScale = computed(() => Math.max(25, Math.min(300, Number(route.query.content_scale) || 100)) / 100)
const payload = ref<TFTOverlayPayload | null>(null)
const moduleRunning = ref(false)
const requestFailed = ref(false)
const iconFailed = ref(false)
const modeNames: Record<string, string> = { solo: '单人排位', double_up: '双人排位', normal: '普通匹配' }
const tierNames: Record<string, string> = {
  IRON: '坚韧黑铁', BRONZE: '英勇黄铜', SILVER: '不屈白银', GOLD: '荣耀黄金',
  PLATINUM: '华贵铂金', EMERALD: '流光翡翠', DIAMOND: '璀璨钻石',
  MASTER: '超凡大师', GRANDMASTER: '傲世宗师', CHALLENGER: '最强王者',
}
const history = computed(() => payload.value?.history)
const mode = computed(() => payload.value?.mode ?? 'solo')
const modeName = computed(() => modeNames[mode.value] ?? '云顶之弈')
const rank = computed(() => history.value?.ranked)
const rankTitle = computed(() => {
  const status = history.value?.rank_status
  if (status === 'unranked') return '未定级'
  if (status === 'provisional') return '定级中'
  if (status === 'unavailable') return '段位获取失败'
  if (status === 'client_unavailable') return '尚未连接游戏客户端'
  if (status !== 'ranked' || !rank.value?.tier) return '暂无段位数据'
  const tier = rank.value.tier.toUpperCase()
  if (!tierNames[tier]) return '暂无段位数据'
  const division = ['IRON', 'BRONZE', 'SILVER', 'GOLD', 'PLATINUM', 'EMERALD', 'DIAMOND'].includes(tier) && rank.value.division ? ' ' + rank.value.division : ''
  return tierNames[tier] + division
})
const rankIcon = computed(() => {
  const status = history.value?.rank_status
  if (status === 'unranked') return '/assets/tft/rank/unranked.svg'
  if (status !== 'ranked' || !rank.value?.tier) return ''
  return '/api/tft/rank-icon?tier=' + encodeURIComponent(rank.value.tier.toLowerCase())
})
const rankCaption = computed(() => mode.value === 'normal' ? '单人排位段位参考' : '当前段位')
const averagePlace = computed(() => history.value?.batch?.current_batch_count ? history.value.batch.average_placement.toFixed(1) : '--')
const matches = computed(() => history.value?.batch?.recent_matches ?? [])
const placementClass = (placement: number) => placement >= 1 && placement <= 6 ? 'placement-' + placement : 'placement-last'

async function refreshModuleStatus() {
  try {
    const response = await fetch('/api/tft/status', { cache: 'no-store' })
    const data = await response.json() as { running?: boolean }
    moduleRunning.value = response.ok && data.running === true
    if (!moduleRunning.value) payload.value = null
  } catch {
    moduleRunning.value = false
    payload.value = null
  }
}

async function load() {
  if (!moduleRunning.value) return
  try {
    const response = await fetch('/api/tft/overlay', { cache: 'no-store' })
    if (!response.ok) throw new Error('HTTP ' + response.status)
    payload.value = await response.json() as TFTOverlayPayload
    requestFailed.value = false
    iconFailed.value = false
  } catch {
    requestFailed.value = true
  }
}

async function initializeOverlay() {
  await refreshModuleStatus()
  if (moduleRunning.value) await load()
  await nextTick()
  window.parent.postMessage({ type: 'tft-overlay-ready' }, window.location.origin)
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void initializeOverlay()
  timer = setInterval(() => {
    void refreshModuleStatus().then(() => { if (moduleRunning.value) void load() })
  }, 1000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <main class="tft-overlay-root" :style="{ '--content-scale': contentScale }">
    <section v-if="moduleRunning && payload" class="tft-bar">
      <div class="top-panel">
        <div class="rank-content">
          <img v-if="rankIcon && !iconFailed" class="rank-emblem" :src="rankIcon" :alt="rankTitle" @error="iconFailed = true" />
          <div v-else class="rank-placeholder">?</div>
          <div class="rank-info">
          <div v-if="payload.account_id" class="account-id">{{ payload.account_id }}</div>
          <strong>{{ rankTitle }}</strong>
          <span v-if="history?.rank_status === 'ranked' && rank?.fields?.includes('leaguePoints')" class="rank-lp">{{ rank.league_points ?? 0 }} 胜点</span>
          <span v-else-if="history?.rank_status === 'provisional'" class="rank-caption">剩余 {{ rank?.provisional_games_remaining ?? 0 }} 场定级</span>
          <span v-else class="rank-caption">{{ rankCaption }}</span>
        </div>
      </div>

        <div class="average-panel">
          <strong>{{ averagePlace }}</strong>
          <span class="metric-label">Avg. Place</span>
        </div>
        <div class="mode-badge">{{ modeName }}</div>
      </div>

      <div class="matches-panel">
        <div v-if="matches.length" class="placement-list">
          <span v-for="(match, index) in matches" :key="match.match_id || index" class="placement" :class="placementClass(match.placement)">{{ match.placement }}</span>
        </div>
        <div v-else class="empty-matches">暂无战绩</div>
      </div>
    </section>
  </main>
</template>

<style>
html, body, #app {
  width: 100%;
  height: 100%;
  margin: 0;
  overflow: hidden;
  background: transparent !important;
}
.tft-overlay-root {
  box-sizing: border-box;
  width: 100%;
  min-height: 100%;
  padding: 8px;
  display: flex;
  align-items: flex-start;
  justify-content: flex-start;
  transform: scale(var(--content-scale));
  transform-origin: top left;
  color: #f8fafc;
  font-family: "Microsoft YaHei", "Segoe UI", sans-serif;
}
.tft-bar {
  box-sizing: border-box;
  display: grid;
  grid-template-columns: minmax(260px, 1fr);
  grid-template-areas: "top" "matches";
  align-items: center;
  column-gap: 24px;
  row-gap: 2px;
  width: max-content;
  max-width: calc(100vw - 16px);
  min-height: 126px;
  padding: 14px 20px;
  background: transparent;

}
 .top-panel { grid-area: top; position: relative; display: grid; grid-template-columns: minmax(0, 1fr) 120px; align-items: center; gap: 0; width: 520px; height: 120px; min-height: 120px; box-sizing: border-box; padding: 0 20px 0 0; border: 0; border-radius: 14px; background: linear-gradient(110deg, rgba(10,17,31,.96), rgba(24,31,48,.92)); box-shadow: inset 0 0 0 1px rgba(226,232,240,.24), 0 8px 28px rgba(0,0,0,.34); backdrop-filter: blur(12px); }
.rank-content { display: flex; align-items: center; gap: 18px; min-width: 0; padding: 0 4px; }
.rank-emblem { display: block; width: auto; height: auto; max-width: 104px; max-height: 104px; flex: none; object-fit: contain; object-position: center; }
.rank-placeholder { display: grid; place-items: center; width: 104px; height: 104px; flex: none; border: 1px solid rgba(255,255,255,.2); border-radius: 50%; color: rgba(255,255,255,.5); font-size: 30px; }
.rank-info { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.account-id { color: #cbd5e1; font-size: 13px; font-weight: 600; letter-spacing: .02em; }
.rank-info strong { color: #fff; font-size: 22px; line-height: 1.2; white-space: nowrap; }
.rank-lp { color: #facc15; font-size: 15px; font-weight: 700; }
.rank-caption { color: #94a3b8; font-size: 12px; }
 .average-panel { display: flex; flex-direction: column; align-items: flex-end; justify-content: center; justify-self: stretch; gap: 2px; min-width: 120px; padding: 0; text-align: right; }
.metric-label { color: #94a3b8; font-size: 13px; white-space: nowrap; }
.average-panel strong { color: #f8fafc; font-size: 38px; line-height: 1.05; font-variant-numeric: tabular-nums; }

 .mode-badge { position: absolute; top: 10px; right: 12px; padding: 4px 10px; border-radius: 999px; background: rgba(148,163,184,.2); color: #e2e8f0; font-size: 12px; font-weight: 700; }
.matches-panel { grid-area: matches; display: flex; flex-direction: column; min-width: 0; padding: 0; background: transparent; border: 0; box-shadow: none; }

.placement-list { display: grid; grid-template-columns: repeat(15, minmax(0, 1fr)); align-items: center; gap: 2px; width: 520px; max-width: 100%; box-sizing: border-box; }
.placement { display: grid; place-items: center; width: 100%; min-width: 0; height: 36px; border-radius: 6px; font-size: 16px; font-weight: 800; font-variant-numeric: tabular-nums; }
.placement-1 { color: #422006; background: linear-gradient(135deg,#fde047,#eab308); }
.placement-2 { color: #172554; background: linear-gradient(135deg,#bfdbfe,#3b82f6); }
.placement-3 { color: #fff; background: linear-gradient(135deg,#a16207,#713f12); }
.placement-4, .placement-5 { color: #fff; background: linear-gradient(135deg,#d1d5db,#6b7280); }
.placement-6 { color: #fff; background: linear-gradient(135deg,#8b5cf6,#5b21b6); }
.placement-last { color: rgba(255,255,255,.62); background: linear-gradient(135deg,#374151,#111827); }
.empty-matches { color: #64748b; font-size: 12px; }
.overlay-state { padding: 14px 18px; border: 1px solid rgba(148,163,184,.2); border-radius: 10px; background: rgba(15,23,42,.86); color: #94a3b8; font-size: 13px; }
@media (max-width: 820px) {
  .tft-bar { width: 100%; gap: 12px; }
  .top-panel { grid-template-columns: minmax(0, 1fr) auto; gap: 12px; padding: 0 14px; }
  .average-panel { align-items: center; justify-self: center; }
  .mode-badge { top: 6px; right: 8px; }
  .placement-list { flex-wrap: wrap; }
}
</style>
