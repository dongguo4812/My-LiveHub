<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'

type RecognitionItem = {
  name?: string
  level?: string
  icon_data_url?: string
  recognized: boolean
}
type RecognitionRecord = {
  image_path: string
  thumbnail_data_url?: string
  recognized_at: string
  items: RecognitionItem[]
}
type DisplayCard = {
  key: string
  name: string
  image: string
  level?: string
  unmatched: boolean
}

const route = useRoute()
const contentScale = computed(() => Math.max(25, Math.min(300, Number(route.query.content_scale) || 100)) / 100)
const moduleRunning = ref(false)
const records = ref<RecognitionRecord[]>([])
const failedImages = ref(new Set<string>())
const cards = computed<DisplayCard[]>(() => {
  const result: DisplayCard[] = []
  // The backend stores newest records first. Reverse them so new cards append
  // at the bottom; the bottom-anchored grid then pushes earlier rows upward.
  for (const record of [...records.value].reverse()) {
    const matched = (record.items ?? []).filter(item => item.recognized && item.icon_data_url)
    if (matched.length) {
      matched.forEach((item, index) => result.push({
        key: record.image_path + ':' + index,
        name: item.name ?? '',
        image: item.icon_data_url ?? record.thumbnail_data_url ?? '',
        level: item.level,
        unmatched: false,
      }))
    } else if (record.thumbnail_data_url) {
      result.push({
        key: record.image_path + ':unmatched',
        name: '未匹配到海克斯',
        image: record.thumbnail_data_url,
        unmatched: true,
      })
    }
  }
  return result.slice(-6)
})
const qualityClass = (level?: string) => ({
  kSilver: 'quality-silver',
  kGold: 'quality-gold',
  kPrismatic: 'quality-prismatic',
} as Record<string, string>)[level ?? ''] ?? ''

async function refreshModuleStatus() {
  try {
    const response = await fetch('/api/tft/status', { cache: 'no-store' })
    const data = await response.json() as { running?: boolean }
    moduleRunning.value = response.ok && data.running === true
    if (!moduleRunning.value) records.value = []
  } catch {
    moduleRunning.value = false
    records.value = []
  }
}

async function load() {
  if (!moduleRunning.value) return
  try {
    const response = await fetch('/api/tft/augments', { cache: 'no-store' })
    if (!response.ok) throw new Error('HTTP ' + response.status)
    const data = await response.json() as { records?: RecognitionRecord[] }
    records.value = data.records ?? []
  } catch {
    // Keep the last valid display while the local service is temporarily busy.
  }
}

function onImageError(card: DisplayCard) {
  failedImages.value = new Set(failedImages.value).add(card.key)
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
  <main class="tft-augment-overlay" :style="{ '--content-scale': contentScale }">
    <article v-if="moduleRunning" v-for="card in cards" :key="card.key" class="augment-card" :class="[qualityClass(card.level), { unmatched: card.unmatched }]">
      <img
        v-if="card.unmatched && !failedImages.has(card.key)"
        class="unmatched-screenshot"
        :src="card.image"
        :alt="card.name"
        @error="onImageError(card)"
      >
      <template v-else-if="!card.unmatched">
        <img v-if="!failedImages.has(card.key)" :src="card.image" :alt="card.name" @error="onImageError(card)">
        <span v-if="card.name" class="augment-name">{{ card.name }}</span>
      </template>
    </article>
  </main>
</template>

<style>
html, body, #app {
  width: 100%;
  height: 100%;
  min-height: 100%;
  margin: 0;
  overflow: hidden;
  background: transparent !important;
}
.tft-augment-overlay {
  position: fixed;
  left: 8px;
  bottom: 8px;
  display: grid;
  grid-template-columns: repeat(2, 254px);
  grid-auto-flow: row;
  grid-auto-rows: minmax(68px, auto);
  align-content: end;
  align-items: end;
  gap: 8px;
  width: max-content;
  max-width: calc(100vw - 16px);
  max-height: calc(100vh - 16px);
  transform: scale(var(--content-scale));
  transform-origin: bottom left;
  overflow: hidden;
  color: #f3f6fb;
  font: 15px/1.5 "Microsoft YaHei", sans-serif;
}
.augment-card {
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 8px;
  width: 254px;
  min-width: 0;
  min-height: 68px;
  padding: 7px 10px;
  overflow: hidden;
  background: rgba(12,15,22,.88);
  border: 1px solid rgba(255,255,255,.18);
  border-radius: 9px;
  box-shadow: 0 2px 8px #0005;
}
.augment-card img {
  display: block;
  flex: 0 0 54px;
  width: 54px;
  height: 54px;
  object-fit: contain;
}
.augment-name {
  min-width: 0;
  flex: 1 1 auto;
  color: #f3f6fb;
  font-size: 17px;
  font-weight: 700;
  text-shadow: 0 1px 3px #000;
  overflow-wrap: anywhere;
}
.augment-card.unmatched .unmatched-screenshot {
  flex: 1 1 auto;
  width: 100%;
  height: 54px;
  min-width: 0;
  min-height: 0;
  max-width: 100%;
  max-height: 54px;
  object-fit: contain;
  object-position: center;
}
.quality-silver {
  border-color: #b4b4b4 !important;
  background-color: rgba(35,35,34,.94) !important;
  box-shadow: 0 0 0 1px rgba(220,220,220,.12),0 2px 9px rgba(190,200,215,.18);
}
.quality-gold {
  border-color: #ffb700 !important;
  background-color: rgba(50,37,5,.94) !important;
  box-shadow: 0 0 0 1px rgba(255,183,0,.18),0 2px 12px rgba(255,183,0,.22);
}
.quality-prismatic {
  border: 1px solid transparent !important;
  background: linear-gradient(rgba(45,37,66,.96),rgba(45,37,66,.96)) padding-box,linear-gradient(120deg,#8d68ff,#5ddcff,#f18cff,#ffd36a,#8d68ff) border-box !important;
  box-shadow: 0 0 0 1px rgba(180,140,255,.22),0 2px 14px rgba(151,108,255,.24);
}
</style>
