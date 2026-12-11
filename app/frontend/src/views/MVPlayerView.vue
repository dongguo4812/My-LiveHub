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
const isFavorite = ref(false)
const id = computed(() => String(route.query.id ?? ''))
const title = computed(() => String(route.query.title ?? 'MV 播放器'))
const artist = computed(() => String(route.query.artist ?? ''))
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
async function refreshFavoriteState() {
  try {
    const snapshot = await MVService.ListMVFavorites(100, 0)
    isFavorite.value = snapshot.items.some(item => item.id === id.value)
  } catch {
    isFavorite.value = false
  }
}

async function toggleFavorite() {
  try {
    isFavorite.value = await MVService.ToggleMVFavorite({
      id: id.value,
      title: title.value,
      artist: artist.value,
      cover_url: cover.value,
      duration_ms: 0,
    }, !isFavorite.value)
    ElMessage.success(isFavorite.value ? '已收藏 MV' : '已取消收藏')
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : String(reason))
  }
}

function closePlayer() {
  void router.push(returnPath.value)
}

onMounted(() => {
  void loadPlayback()
  void refreshFavoriteState()
})
watch(id, () => {
  void loadPlayback()
  void refreshFavoriteState()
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
  <section class="mv-player-page">
    <header class="player-heading">
      <el-button @click="closePlayer">返回</el-button>
      <div class="player-title">
        <strong>{{ title }}</strong>
        <span>{{ artist }}</span>
      </div>
      <div class="player-actions">
        <el-select v-model="quality" style="width:150px" @change="loadPlayback">
          <el-option v-for="option in qualityOptions" :key="option.value" :label="option.label" :value="option.value" />
        </el-select>
        <span class="actual-quality">{{ actualQuality ? actualQuality + 'P' : '画质待定' }}</span>
        <el-button :type="isFavorite ? 'warning' : 'default'" @click="toggleFavorite">{{ isFavorite ? '已收藏' : '收藏' }}</el-button>
      </div>
    </header>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <div v-loading="loading" class="video-stage">
      <video ref="videoElement" controls playsinline :poster="cover" @ended="playNext" />
      <el-empty v-if="!playbackURL && !loading && !error" description="正在准备播放资源" />
    </div>
  </section>
</template>

<style scoped>
.mv-player-page{display:flex;flex-direction:column;gap:16px;min-height:calc(100vh - 150px)}.player-heading{display:flex;align-items:center;gap:16px}.player-title{display:flex;flex:1;min-width:0;flex-direction:column;gap:4px}.player-title strong{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.player-title span{color:var(--el-text-color-secondary);font-size:13px}.player-actions{display:flex;align-items:center;gap:8px}.actual-quality{color:var(--el-text-color-secondary);font-size:12px;white-space:nowrap}.video-stage{display:flex;flex:1;min-height:420px;align-items:center;justify-content:center;overflow:hidden;border-radius:12px;background:#08090d}.video-stage video{display:block;width:100%;max-height:calc(100vh - 250px);aspect-ratio:16/9;object-fit:contain}
</style>
