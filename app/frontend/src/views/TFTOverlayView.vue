<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'

type TFTMatch = { match_id: string; placement: number; game_start_ms: number }
type TFTRank = { tier?: string; division?: string; league_points?: number; fields?: string[] }
type TFTBatch = { average_placement: number; current_batch_count: number; recent_matches: TFTMatch[] }
type TFTHistory = { mode: string; rank_status: string; ranked: TFTRank; batch: TFTBatch }
type TFTOverlayPayload = { mode: string; max_games: number; region: string; history: TFTHistory }

const payload = ref<TFTOverlayPayload | null>(null)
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
const averagePlace = computed(() => history.value?.batch?.current_batch_count ? history.value.batch.average_placement.toFixed(2) : '--')
const matches = computed(() => history.value?.batch?.recent_matches ?? [])
const placementClass = (placement: number) => placement >= 1 && placement <= 6 ? 'placement-' + placement : 'placement-last'

async function load() {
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

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void load()
  timer = setInterval(() => void load(), 2500)
})
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <main class="tft-overlay-root">
    <section v-if="payload" class="tft-bar">
      <div class="rank-panel">
        <img v-if="rankIcon && !iconFailed" class="rank-emblem" :src="rankIcon" :alt="rankTitle" @error="iconFailed = true" />
        <div v-else class="rank-emblem rank-emblem-placeholder">?</div>
        <div class="rank-copy">
          <div class="eyebrow">{{ modeName }} · {{ payload.region }}</div>
          <strong>{{ rankTitle }}</strong>
          <span v-if="history?.rank_status === 'ranked' && rank?.fields?.includes('leaguePoints')" class="rank-lp">{{ rank.league_points }} LP</span>
          <span v-else class="rank-caption">{{ rankCaption }}</span>
        </div>
      </div>

      <div class="average-panel">
        <span class="metric-label">当前批次 Avg. Place</span>
        <strong>{{ averagePlace }}</strong>
        <small>{{ history?.batch?.current_batch_count ?? 0 }} 场对局</small>
      </div>

      <div class="matches-panel">
        <div class="matches-heading">
          <span>最近战绩</span>
          <small>{{ matches.length }} / {{ payload.max_games }}</small>
        </div>
        <div v-if="matches.length" class="placement-list">
          <span v-for="(match, index) in matches" :key="match.match_id || index" class="placement" :class="placementClass(match.placement)">{{ match.placement }}</span>
        </div>
        <div v-else class="empty-matches">暂无当前批次战绩</div>
      </div>
    </section>
    <div v-else class="overlay-state">{{ requestFailed ? 'TFT 战绩数据暂时不可用' : '正在读取 TFT 战绩…' }}</div>
  </main>
</template>

<style>
:global(html), :global(body), :global(#app) {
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
  color: #f8fafc;
  font-family: "Microsoft YaHei", "Segoe UI", sans-serif;
}
.tft-bar {
  box-sizing: border-box;
  display: grid;
  grid-template-columns: minmax(260px, auto) 140px minmax(0, auto);
  align-items: center;
  gap: 24px;
  width: max-content;
  max-width: calc(100vw - 16px);
  min-height: 126px;
  padding: 14px 20px;
  border: 1px solid rgba(226, 232, 240, .24);
  border-radius: 14px;
  background: linear-gradient(110deg, rgba(10, 17, 31, .96), rgba(24, 31, 48, .92));
  box-shadow: 0 8px 28px rgba(0, 0, 0, .34);
  backdrop-filter: blur(12px);
}
.rank-panel { display: flex; align-items: center; gap: 14px; min-width: 0; }
.rank-emblem { width: 88px; height: 88px; object-fit: contain; flex: none; }
.rank-emblem-placeholder { display: grid; place-items: center; border: 1px solid rgba(255,255,255,.2); border-radius: 50%; color: rgba(255,255,255,.5); font-size: 30px; }
.rank-copy { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.eyebrow { color: #94a3b8; font-size: 12px; letter-spacing: .08em; }
.rank-copy strong { color: #fff; font-size: 22px; line-height: 1.2; white-space: nowrap; }
.rank-lp { color: #facc15; font-size: 15px; font-weight: 700; }
.rank-caption { color: #94a3b8; font-size: 12px; }
.average-panel { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px; min-width: 120px; padding: 0 18px; border-left: 1px solid rgba(148,163,184,.22); border-right: 1px solid rgba(148,163,184,.22); }
.metric-label { color: #94a3b8; font-size: 11px; white-space: nowrap; }
.average-panel strong { color: #f8fafc; font-size: 34px; line-height: 1.1; font-variant-numeric: tabular-nums; }
.average-panel small, .matches-heading small { color: #64748b; font-size: 11px; }
.matches-panel { display: flex; flex-direction: column; gap: 9px; min-width: 0; }
.matches-heading { display: flex; align-items: center; justify-content: space-between; gap: 14px; color: #cbd5e1; font-size: 12px; }
.placement-list { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; max-width: min(58vw, 900px); }
.placement { display: grid; place-items: center; width: 34px; height: 36px; border-radius: 6px; font-size: 16px; font-weight: 800; font-variant-numeric: tabular-nums; }
.placement-1 { color: #422006; background: linear-gradient(135deg,#fde047,#eab308); }
.placement-2 { color: #172554; background: linear-gradient(135deg,#bfdbfe,#3b82f6); }
.placement-3 { color: #fff; background: linear-gradient(135deg,#a16207,#713f12); }
.placement-4, .placement-5 { color: #fff; background: linear-gradient(135deg,#d1d5db,#6b7280); }
.placement-6 { color: #fff; background: linear-gradient(135deg,#8b5cf6,#5b21b6); }
.placement-last { color: rgba(255,255,255,.62); background: linear-gradient(135deg,#374151,#111827); }
.empty-matches { color: #64748b; font-size: 12px; }
.overlay-state { padding: 14px 18px; border: 1px solid rgba(148,163,184,.2); border-radius: 10px; background: rgba(15,23,42,.86); color: #94a3b8; font-size: 13px; }
@media (max-width: 820px) {
  .tft-bar { grid-template-columns: 1fr; gap: 12px; width: 100%; }
  .average-panel { align-items: flex-start; border: 0; border-top: 1px solid rgba(148,163,184,.22); border-bottom: 1px solid rgba(148,163,184,.22); padding: 10px 0; }
  .placement-list { flex-wrap: wrap; }
}
</style>
