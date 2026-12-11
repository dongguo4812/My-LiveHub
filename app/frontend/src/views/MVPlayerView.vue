<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

const route = useRoute()
const router = useRouter()
const videoElement = ref<HTMLVideoElement | null>(null)
const quality = ref(0)
const actualQuality = ref(0)
const playbackURL = ref('')
const loading = ref(false)
const error = ref('')
const id = computed(() => String(route.query.id ?? ''))
const cover = computed(() => String(route.query.cover ?? ''))
const returnPath = computed(() => {
  const value = String(route.query.from ?? '/mv')
  return value.startsWith('/') && !value.startsWith('//') ? value : '/mv'
})
const qualityOptions = [
  { label: '自动（最高画质）', value: 0 },
  { label: '1080P', value: 1080 },
  { label: '720P', value: 720 },
  { label: '480P', value: 480 },
  { label: '240P', value: 240 },
]
type QueueItem = { id: string; title: string; artist?: string; cover_url?: string; duration_ms?: number }
const queue = computed<QueueItem[]>(() => {
  try {
    const raw = route.query.queue
    if (typeof raw !== 'string') return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter(item => item && typeof item.id === 'string') : []
  } catch {
    return []
  }
})
const queueIndex = computed(() => {
  const value = Number(route.query.queueIndex ?? 0)
  return Number.isInteger(value) && value >= 0 ? value : 0
})

function findPlaybackURL(value: unknown): string {
  if (typeof value === 'string' && /^https?:\/\//i.test(value)) return value
  if (Array.isArray(value)) {
    for (const item of value) {
      const result = findPlaybackURL(item)
      if (result) return result
    }
  } else if (value && typeof value === 'object') {
    const object = value as Record<string, unknown>
    for (const [key, item] of Object.entries(object)) {
      if (key.toLowerCase() === 'url' && typeof item === 'string' && /^https?:\/\//i.test(item)) return item
    }
    for (const item of Object.values(object)) {
      const result = findPlaybackURL(item)
      if (result) return result
    }
  }
  return ''
}

async function loadPlayback(requestedQuality = quality.value) {
  if (!id.value) {
    error.value = '缺少 MV ID'
    return
  }
  loading.value = true
  error.value = ''
  playbackURL.value = ''
  actualQuality.value = 0
  const candidates = requestedQuality === 0 ? [1080, 720, 480, 240] : [requestedQuality]
  const failures: string[] = []
  try {
    for (const candidate of candidates) {
      try {
        const result = await MVService.GetMVPlaybackURL(id.value, candidate)
        const url = findPlaybackURL(result)
        if (!url) throw new Error('未返回播放地址')
        playbackURL.value = url
        actualQuality.value = candidate
        await nextTick()
        if (videoElement.value) {
          videoElement.value.src = url
          videoElement.value.load()
          try { await videoElement.value.play() } catch { /* Browser autoplay may require a user gesture. */ }
        }
        return
      } catch (reason) {
        failures.push(reason instanceof Error ? reason.message : String(reason))
        if (requestedQuality !== 0) throw reason
      }
    }
    throw new Error('该 MV 没有可用的播放画质：' + failures.join('；'))
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    loading.value = false
  }
}

function playNext() {
  const nextIndex = queueIndex.value + 1
  const next = queue.value[nextIndex]
  if (!next) {
    ElMessage.info('收藏列表已播放完毕')
    return
  }
  void router.replace({
    path: '/mv/player',
    query: {
      ...route.query,
      id: next.id,
      title: next.title,
      artist: next.artist ?? '',
      cover: next.cover_url ?? '',
      queueIndex: String(nextIndex),
    },
  })
}
function closePlayer() {
  MVService.CloseMVPlayerWindow()
}

onMounted(() => {
  void loadPlayback()
})
watch(id, () => {
  void loadPlayback()
})
onBeforeUnmount(() => {
  if (videoElement.value) {
    videoElement.value.pause()
    videoElement.value.removeAttribute('src')
    videoElement.value.load()
  }
  playbackURL.value = ''
})
</script>

<template>
  <main class="mv-pip-player">
    <div class="drag-strip" aria-hidden="true"></div>
    <button class="close-button" type="button" aria-label="关闭播放器" title="关闭播放器" @click="closePlayer">×</button>
    <video
      ref="videoElement"
      class="mv-video"
      controls
      autoplay
      playsinline
      :poster="cover"
      @ended="playNext"
    />
    <div v-if="loading" class="player-status">正在加载</div>
    <div v-if="error" class="player-error">{{ error }}</div>
  </main>
</template>

<style scoped>
.mv-pip-player{position:fixed;inset:0;width:100%;height:100%;overflow:hidden;background:#000}
.mv-video{display:block;width:100%;height:100%;object-fit:contain;background:#000}
.drag-strip{position:absolute;z-index:3;top:0;left:0;right:44px;height:24px;--wails-draggable:drag;opacity:0}
.close-button{position:absolute;z-index:4;top:8px;right:8px;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:rgba(0,0,0,.58);color:#fff;font-size:22px;line-height:26px;cursor:pointer;opacity:0;transition:opacity .15s}
.mv-pip-player:hover .close-button,.close-button:focus-visible{opacity:1}
.player-status,.player-error{position:absolute;z-index:2;left:50%;top:12px;transform:translateX(-50%);max-width:90%;padding:6px 10px;border-radius:6px;background:rgba(0,0,0,.72);color:#fff;font-size:12px;pointer-events:none}
.player-error{top:auto;bottom:48px;color:#ffb4b4}
</style>
