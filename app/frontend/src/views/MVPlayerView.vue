<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

const route = useRoute()
const router = useRouter()
const videoElement = ref<HTMLVideoElement | null>(null)
const loading = ref(false)
const error = ref('')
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

async function canReadVideoPixels(url: string): Promise<boolean> {
  const controller = new AbortController()
  const timeout = window.setTimeout(() => controller.abort(), 5000)
  try {
    // Probe CORS before enabling crossOrigin on the video. If the CDN does not
    // permit pixel access, leave the video untouched so playback still works.
    const response = await fetch(url, {
      method: 'GET',
      mode: 'cors',
      headers: { Range: 'bytes=0-0' },
      signal: controller.signal,
    })
    await response.body?.cancel()
    return response.ok
  } catch {
    return false
  } finally {
    window.clearTimeout(timeout)
  }
}

async function loadPlayback() {
  if (!id.value) {
    error.value = '缺少 MV ID'
    return
  }
  loading.value = true
  error.value = ''
  bottomCropRatio.value = 0
  cropSamples = []
  cropAnalysisAttempts = 0
  cropDetectionLocked = false
  lastCropAnalysisAt = 0
  lastRequestedWidth = 0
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
          const canInspectPixels = await canReadVideoPixels(url)
          if (canInspectPixels) videoElement.value.crossOrigin = 'anonymous'
          else videoElement.value.removeAttribute('crossorigin')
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
const bottomCropRatio = ref(0)
let cropSamples: number[] = []
let cropAnalysisAttempts = 0
let cropDetectionLocked = false
let lastCropAnalysisAt = 0
let lastRequestedWidth = 0
let cropCanvas: HTMLCanvasElement | null = null
let cropContext: CanvasRenderingContext2D | null = null

function fitPlayerWidth() {
  const video = videoElement.value
  if (!video || !video.videoWidth || !video.videoHeight) return
  // The window height stays fixed. Width follows the visible picture after
  // removing the detected bottom strip, not the encoded frame's full height.
  const visibleHeight = video.videoHeight * (1 - bottomCropRatio.value)
  const height = window.innerHeight
  if (!height || visibleHeight <= 0) return
  const width = Math.max(270, Math.round(height * video.videoWidth / visibleHeight))
  if (Math.abs(width - lastRequestedWidth) < 3) return
  lastRequestedWidth = width
  MVService.ResizeMVPlayerWindow(width)
}

function detectBottomBlackBar(): number {
  const video = videoElement.value
  if (!video || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || !video.videoWidth || !video.videoHeight) return 0
  if (!cropCanvas) {
    cropCanvas = document.createElement('canvas')
    cropCanvas.width = 160
    cropCanvas.height = 90
    cropContext = cropCanvas.getContext('2d', { willReadFrequently: true })
  }
  if (!cropContext) return 0
  try {
    cropContext.drawImage(video, 0, 0, cropCanvas.width, cropCanvas.height)
    const pixels = cropContext.getImageData(0, 0, cropCanvas.width, cropCanvas.height).data
    const width = cropCanvas.width
    const height = cropCanvas.height
    const isBlackRow = (y: number) => {
      let dark = 0
      let samples = 0
      // Ignore the outermost edges, where subtitles or compression artifacts
      // are more likely to produce isolated pixels.
      for (let x = 8; x < width - 8; x += 4) {
        const offset = (y * width + x) * 4
        const r = pixels[offset]
        const g = pixels[offset + 1]
        const b = pixels[offset + 2]
        if (r <= 48 && g <= 48 && b <= 48 && Math.max(r, g, b) - Math.min(r, g, b) <= 24) dark++
        samples++
      }
      return dark / samples >= 0.90
    }

    let blackRows = 0
    const maxRows = Math.floor(height * 0.25)
    for (let y = height - 1; y >= height - maxRows; y--) {
      if (!isBlackRow(y)) break
      blackRows++
    }
    // Ignore tiny borders and unusually large dark areas (likely scene content).
    if (blackRows < Math.ceil(height * 0.02) || blackRows > maxRows) return 0
    // The row immediately above the detected strip must contain visible image
    // content; this avoids treating a generally dark frame as a letterbox.
    const boundary = height - blackRows - 1
    if (boundary < 0 || isBlackRow(boundary) || isBlackRow(Math.max(0, boundary - 1))) return 0
    return blackRows / height
  } catch {
    // A cross-origin/tainted canvas must never interrupt video playback.
    return 0
  }
}

function analyzeBottomBlackBar() {
  // Ignore frames without a detectable bar instead of treating the first few
  // dark/transition frames as proof that no crop is needed. Once a stable bar
  // is confirmed, lock it so later scene changes cannot resize the window.
  if (cropDetectionLocked) return
  const now = performance.now()
  if (now - lastCropAnalysisAt < 400) return
  lastCropAnalysisAt = now
  cropAnalysisAttempts++

  const detected = detectBottomBlackBar()
  if (detected > 0) cropSamples.push(detected)

  // Use the most recent positive samples only. A dark scene or a frame without
  // a clear bottom border must not dilute otherwise consistent detections.
  const recent = cropSamples.slice(-8)
  if (recent.length >= 5) {
    const sorted = [...recent].sort((a, b) => a - b)
    const median = sorted[Math.floor(sorted.length / 2)]
    const stable = recent.filter(value => Math.abs(value - median) <= 0.025)
    if (stable.length >= 5) {
      const stableSorted = [...stable].sort((a, b) => a - b)
      bottomCropRatio.value = stableSorted[Math.floor(stableSorted.length / 2)]
      cropDetectionLocked = true
      fitPlayerWidth()
      return
    }
  }

  // Bound the search so a video with no detectable letterbox is left intact.
  // This is a one-time decision, not a recurring scene-by-scene adjustment.
  if (cropAnalysisAttempts >= 30) {
    cropDetectionLocked = true
    fitPlayerWidth()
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

onMounted(() => {
  // Restore volume before assigning the media URL, avoiding a brief full-volume start.
  restoreVolume()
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
      @loadeddata="analyzeBottomBlackBar"
      @timeupdate="analyzeBottomBlackBar"
      @ended="playNext"
      @volumechange="persistVolume"
    />
    <div v-if="loading" class="player-status">正在加载</div>
    <div v-if="error" class="player-error">{{ error }}</div>
  </main>
</template>

<style scoped>
.mv-pip-player{position:fixed;inset:0;width:100%;height:100%;overflow:hidden;background:#000}
.mv-video{display:block;width:100%;height:100%;object-fit:cover;object-position:center top;background:#000}
.drag-strip{position:absolute;z-index:3;top:0;left:0;right:44px;height:24px;--wails-draggable:drag;opacity:0}
.mv-info{position:absolute;z-index:4;top:12px;left:12px;max-width:calc(100% - 68px);color:#fff;pointer-events:none;overflow:hidden}.mv-info-title{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:#fff;font-size:21px;font-weight:800;line-height:28px;letter-spacing:.2px}.mv-info-artist{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;margin-top:3px;color:#fff;font-size:16px;font-weight:600;line-height:22px}
.close-button{position:absolute;z-index:4;top:8px;right:8px;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:rgba(0,0,0,.58);color:#fff;font-size:22px;line-height:26px;cursor:pointer;opacity:0;transition:opacity .15s}
.mv-pip-player:hover .close-button,.close-button:focus-visible{opacity:1}
.player-status,.player-error{position:absolute;z-index:2;left:50%;top:12px;transform:translateX(-50%);max-width:90%;padding:6px 10px;border-radius:6px;background:rgba(0,0,0,.72);color:#fff;font-size:12px;pointer-events:none}
.player-error{top:auto;bottom:48px;color:#ffb4b4}
</style>
