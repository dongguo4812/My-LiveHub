<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

const route = useRoute()
const router = useRouter()
const videoElement = ref<HTMLVideoElement | null>(null)
const loading = ref(false)
const error = ref('')
const isPlaying = ref(false)
const MV_PLAYER_VOLUME_KEY = 'mylivehub.mv-player.volume'
const id = computed(() => String(route.query.id ?? ''))
const cover = computed(() => String(route.query.cover ?? ''))
const mvTitle = computed(() => String(route.query.title ?? '').trim() || '未知 MV')
const mvArtist = computed(() => String(route.query.artist ?? '').trim() || '未知歌手')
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

async function loadPlayback() {
  if (!id.value) {
    error.value = '缺少 MV ID'
    return
  }
  loading.value = true
  error.value = ''
  const candidates = [1080, 720, 480, 240]
  const failures: string[] = []
  try {
    for (const candidate of candidates) {
      try {
        const result = await MVService.GetMVPlaybackURL(id.value, candidate)
        const url = findPlaybackURL(result)
        if (!url) throw new Error('未返回播放地址')
        await nextTick()
        if (videoElement.value) {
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

function selectQueueItem(index: number) {
  const next = queue.value[index]
  if (!next || index < 0 || index >= queue.value.length) return
  void router.replace({
    path: '/mv/player',
    query: {
      ...route.query,
      id: next.id,
      title: next.title,
      artist: next.artist ?? '',
      cover: next.cover_url ?? '',
      queueIndex: String(index),
    },
  })
}

function playPrevious() {
  if (queueIndex.value > 0) selectQueueItem(queueIndex.value - 1)
}

function playPrevious() {
  const previousIndex = queueIndex.value - 1
  const previous = queue.value[previousIndex]
  if (!previous) return
  void router.replace({ path: '/mv/player', query: { ...route.query, id: previous.id, title: previous.title, artist: previous.artist ?? '', cover: previous.cover_url ?? '', queueIndex: String(previousIndex) } })
}

function playNext() {
  if (queueIndex.value + 1 < queue.value.length) selectQueueItem(queueIndex.value + 1)
}

async function togglePlayback() {
  const video = videoElement.value
  if (!video) return
  if (video.paused) {
    try {
      await video.play()
    } catch (reason) {
      error.value = reason instanceof Error ? reason.message : String(reason)
    }
  } else {
    video.pause()
  }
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

function handlePlayerCommand(event: StorageEvent) {
  if (event.key !== 'mylivehub.mv.player.command' || !event.newValue) return
  try {
    const payload = JSON.parse(event.newValue) as { command?: string }
    const video = videoElement.value
    if (!video) return
    if (payload.command === 'play') void video.play()
    else if (payload.command === 'pause') video.pause()
    else if (payload.command === 'next') playNext()
    else if (payload.command === 'previous') playPrevious()
  } catch { /* Ignore malformed cross-window commands. */ }
}

onMounted(() => {
  window.addEventListener('storage', handlePlayerCommand)
  // Restore volume before assigning the media URL, avoiding a brief full-volume start.
  restoreVolume()
  void loadPlayback()
})
watch(id, () => {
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
  <main class="mv-player-layout">
    <section class="video-area">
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
        @play="isPlaying = true"
        @pause="isPlaying = false"
        @volumechange="persistVolume"
      />
      <div class="transport-controls">
        <button type="button" :disabled="queueIndex <= 0" title="上一个" aria-label="上一个" @click="playPrevious">|◀</button>
        <button type="button" class="play-toggle" :title="isPlaying ? '暂停' : '播放'" :aria-label="isPlaying ? '暂停' : '播放'" @click="togglePlayback">{{ isPlaying ? '暂停' : '播放' }}</button>
        <button type="button" :disabled="queueIndex + 1 >= queue.length" title="下一个" aria-label="下一个" @click="playNext">▶|</button>
      </div>
      <div v-if="loading" class="player-status">正在加载</div>
      <div v-if="error" class="player-error">{{ error }}</div>
    </section>
    <aside class="playlist-panel">
      <header class="playlist-heading">
        <strong>播放列表</strong>
        <span>{{ queue.length }} 首</span>
      </header>
      <div v-if="queue.length" class="playlist-items">
        <button
          v-for="(item, index) in queue"
          :key="item.id + '-' + index"
          type="button"
          class="playlist-item"
          :class="{ active: index === queueIndex }"
          @click="selectQueueItem(index)"
        >
          <img v-if="item.cover_url" :src="item.cover_url" alt="" />
          <span v-else class="playlist-cover-placeholder">MV</span>
          <span class="playlist-copy">
            <strong>{{ item.title }}</strong>
            <small>{{ item.artist || '未知歌手' }}</small>
          </span>
          <span v-if="index === queueIndex" class="playing-mark">{{ isPlaying ? '正在播放' : '当前' }}</span>
        </button>
      </div>
      <div v-else class="playlist-empty">当前没有可切换的播放列表</div>
    </aside>
  </main>
</template>

<style scoped>
.mv-player-layout{position:fixed;inset:0;display:grid;grid-template-columns:minmax(0,1fr) 280px;width:100%;height:100%;overflow:hidden;background:#000;color:#fff}
.video-area{position:relative;min-width:0;min-height:0;background:#000}
.mv-video{display:block;width:100%;height:100%;object-fit:contain;object-position:center top;background:#000}
.drag-strip{position:absolute;z-index:3;top:0;left:0;right:44px;height:24px;--wails-draggable:drag;opacity:0}
.mv-info{position:absolute;z-index:4;top:12px;left:12px;max-width:calc(100% - 68px);color:#fff;pointer-events:none;overflow:hidden}.mv-info-title{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:#fff;font-size:21px;font-weight:800;line-height:28px;letter-spacing:.2px}.mv-info-artist{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;margin-top:3px;color:#fff;font-size:16px;font-weight:600;line-height:22px}
.close-button{position:absolute;z-index:5;top:8px;right:8px;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:rgba(0,0,0,.58);color:#fff;font-size:22px;line-height:26px;cursor:pointer;opacity:0;transition:opacity .15s}
.video-area:hover .close-button,.close-button:focus-visible{opacity:1}
.transport-controls{position:absolute;z-index:4;left:50%;bottom:42px;display:flex;align-items:center;gap:12px;transform:translateX(-50%);padding:7px 12px;border-radius:22px;background:rgba(0,0,0,.72)}
.transport-controls button{min-width:42px;height:32px;padding:0 10px;border:0;border-radius:16px;background:rgba(255,255,255,.16);color:#fff;cursor:pointer}
.transport-controls button:disabled{opacity:.35;cursor:not-allowed}.transport-controls .play-toggle{min-width:58px;background:var(--el-color-primary,#409eff)}
.playlist-panel{display:flex;flex-direction:column;min-width:0;min-height:0;border-left:1px solid #303030;background:#151515}
.playlist-heading{display:flex;align-items:center;justify-content:space-between;flex:none;padding:17px 14px;border-bottom:1px solid #303030}.playlist-heading strong{font-size:15px}.playlist-heading span{color:#aaa;font-size:12px}
.playlist-items{flex:1;min-height:0;overflow-y:auto;padding:6px}
.playlist-item{display:flex;align-items:center;gap:9px;width:100%;padding:8px;border:0;border-radius:6px;background:transparent;color:#eee;text-align:left;cursor:pointer}
.playlist-item:hover{background:#292929}.playlist-item.active{background:#26394b;color:#fff}
.playlist-item img,.playlist-cover-placeholder{flex:none;width:54px;height:36px;border-radius:4px;object-fit:cover;background:#333}
.playlist-cover-placeholder{display:grid;place-items:center;color:#aaa;font-size:11px}
.playlist-copy{display:flex;flex:1;flex-direction:column;gap:4px;min-width:0}.playlist-copy strong,.playlist-copy small{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.playlist-copy strong{font-size:12px;font-weight:600}.playlist-copy small{color:#aaa;font-size:11px}
.playing-mark{flex:none;color:#68b5ff;font-size:10px}
.playlist-empty{padding:24px 12px;color:#999;font-size:12px;text-align:center}
.player-status,.player-error{position:absolute;z-index:6;left:50%;top:12px;transform:translateX(-50%);max-width:90%;padding:6px 10px;border-radius:6px;background:rgba(0,0,0,.72);color:#fff;font-size:12px;pointer-events:none}
.player-error{top:auto;bottom:90px;color:#ffb4b4}
@media(max-width:620px){.mv-player-layout{grid-template-columns:minmax(0,1fr) 210px}.playlist-item img,.playlist-cover-placeholder{width:42px;height:30px}}
</style>
