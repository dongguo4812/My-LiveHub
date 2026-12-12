<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

const route = useRoute()
const router = useRouter()
const videoElement = ref<HTMLVideoElement | null>(null)
const loading = ref(false)
const error = ref('')
const MV_PLAYER_VOLUME_KEY = 'mylivehub.mv-player.volume'
const PLAYLIST_KEY = 'mylivehub.mv.playlist'
const PLAYBACK_KEY = 'mylivehub.mv.playback'
const COMMAND_KEY = 'mylivehub.mv.player.command'
const id = computed(() => String(route.query.id ?? ''))
const cover = computed(() => String(route.query.cover ?? ''))
const mvTitle = computed(() => String(route.query.title ?? '').trim() || '未知 MV')
const mvArtist = computed(() => String(route.query.artist ?? '').trim() || '未知歌手')
type QueueItem = { id: string; title: string; artist?: string; cover_url?: string; duration_ms?: number }
type PlayerCommand = { command: 'play' | 'pause' | 'previous' | 'next'; at: number }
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
let lastCommandAt = 0

function persistPlaybackState(playing: boolean) {
  try {
    if (queue.value.length) localStorage.setItem(PLAYLIST_KEY, JSON.stringify(queue.value))
    localStorage.setItem(PLAYBACK_KEY, JSON.stringify({
      currentId: id.value,
      currentIndex: queueIndex.value,
      playing,
      updatedAt: Date.now(),
    }))
  } catch (reason) {
    console.warn('MV playback state sync failed:', reason)
  }
}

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

async function loadPlayback() {
  if (!id.value) {
    error.value = '缺少 MV ID'
    return
  }
  persistPlaybackState(false)
  loading.value = true
  error.value = ''
  const candidates = [1080, 720, 480, 240]
  const failures: string[] = []
  try {
    for (const candidate of candidates) {
      try {
        const requestedID = id.value
        const result = await MVService.GetMVPlaybackURL(requestedID, candidate)
        if (requestedID !== id.value) return
        const url = findPlaybackURL(result)
        if (!url) throw new Error('未返回播放地址')
        await nextTick()
        if (videoElement.value && requestedID === id.value) {
          videoElement.value.src = url
          videoElement.value.load()
          try { await videoElement.value.play() } catch { /* Browser autoplay may require a user gesture. */ }
        }
        return
      } catch (reason) {
        failures.push(reason instanceof Error ? reason.message : String(reason))
      }
    }
    throw new Error('该 MV 没有可用的播放画质：' + failures.join('；'))
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    loading.value = false
  }
}

function navigateQueue(offset: -1 | 1) {
  const targetIndex = queueIndex.value + offset
  const target = queue.value[targetIndex]
  if (!target) return
  void router.replace({
    path: '/mv/player',
    query: {
      ...route.query,
      id: target.id,
      title: target.title,
      artist: target.artist ?? '',
      cover: target.cover_url ?? '',
      queueIndex: String(targetIndex),
    },
  })
}
function playNext() {
  if (queueIndex.value + 1 >= queue.value.length) {
    closePlayer()
    return
  }
  navigateQueue(1)
}
function playPrevious() {
  navigateQueue(-1)
}
function handlePlayerCommand(event: StorageEvent) {
  if (event.key !== COMMAND_KEY || !event.newValue) return
  try {
    const payload = JSON.parse(event.newValue) as PlayerCommand
    if (!payload || !Number.isFinite(payload.at) || payload.at <= lastCommandAt) return
    lastCommandAt = payload.at
    switch (payload.command) {
      case 'play':
        if (videoElement.value) void videoElement.value.play().catch(reason => {
          error.value = reason instanceof Error ? reason.message : String(reason)
        })
        break
      case 'pause':
        videoElement.value?.pause()
        break
      case 'previous':
        playPrevious()
        break
      case 'next':
        playNext()
        break
    }
  } catch (reason) {
    console.warn('Invalid MV player command:', reason)
  }
}
function handleVideoPlay() { persistPlaybackState(true) }
function handleVideoPause() {
  if (videoElement.value && !videoElement.value.ended) persistPlaybackState(false)
}
function restoreVolume() {
  const video = videoElement.value
  if (!video) return
  try {
    const saved = Number(localStorage.getItem(MV_PLAYER_VOLUME_KEY))
    if (Number.isFinite(saved) && saved >= 0 && saved <= 1) video.volume = saved
  } catch {
    // If persistent storage is unavailable, retain the browser's default volume.
  }
}

function persistVolume() {
  const video = videoElement.value
  if (!video) return
  try {
    localStorage.setItem(MV_PLAYER_VOLUME_KEY, String(video.volume))
  } catch {
    // Playback should continue even when persistent storage is unavailable.
  }
}

function closePlayer() {
  MVService.CloseMVPlayerWindow()
}

onMounted(() => {
  restoreVolume()
  window.addEventListener('storage', handlePlayerCommand)
  void loadPlayback()
})
watch([id, queueIndex], () => {
  void loadPlayback()
})
onBeforeUnmount(() => {
  window.removeEventListener('storage', handlePlayerCommand)
  if (videoElement.value) {
    videoElement.value.pause()
    videoElement.value.removeAttribute('src')
    videoElement.value.load()
  }
})
</script>

<template>
  <main class="mv-pip-player">
    <div class="drag-strip" aria-hidden="true"></div>
    <div class="mv-info" aria-live="polite">
      <div class="mv-info-title">{{ mvTitle }}</div>
      <div class="mv-info-artist">{{ mvArtist }}</div>
    </div>
    <button class="close-button" type="button" aria-label="关闭播放器" title="关闭播放器" @click="closePlayer">×</button>
    <video
      ref="videoElement"
      class="mv-video"
      controls
      autoplay
      playsinline
      :poster="cover"
      @ended="playNext"
      @play="handleVideoPlay"
      @pause="handleVideoPause"
      @volumechange="persistVolume"
    />
    <div v-if="loading" class="player-status">正在加载</div>
    <div v-if="error" class="player-error">{{ error }}</div>
  </main>
</template>

<style scoped>
.mv-pip-player{position:fixed;inset:0;width:100%;height:100%;overflow:hidden;background:#000}
.mv-video{display:block;width:100%;height:100%;object-fit:contain;object-position:center top;background:#000}
.drag-strip{position:absolute;z-index:3;top:0;left:0;right:44px;height:24px;--wails-draggable:drag;opacity:0}
.mv-info{position:absolute;z-index:4;top:12px;left:12px;max-width:calc(100% - 68px);color:#35e6ff;pointer-events:none;overflow:hidden}.mv-info-title{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:#35e6ff;font-size:21px;font-weight:800;line-height:28px;letter-spacing:.2px}.mv-info-artist{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;margin-top:3px;color:#35e6ff;font-size:16px;font-weight:600;line-height:22px}
.close-button{position:absolute;z-index:4;top:8px;right:8px;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:rgba(0,0,0,.58);color:#fff;font-size:22px;line-height:26px;cursor:pointer;opacity:0;transition:opacity .15s}
.mv-pip-player:hover .close-button,.close-button:focus-visible{opacity:1}
.player-status,.player-error{position:absolute;z-index:2;left:50%;top:12px;transform:translateX(-50%);max-width:90%;padding:6px 10px;border-radius:6px;background:rgba(0,0,0,.72);color:#fff;font-size:12px;pointer-events:none}
.player-error{top:auto;bottom:48px;color:#ffb4b4}
</style>