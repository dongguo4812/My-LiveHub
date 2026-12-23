<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Events, Window as WailsWindow } from '@wailsio/runtime'
import {
  danmakuDisplaySettings,
  danmakuWindowState,
  loadDanmakuDisplaySettings,
  loadDanmakuDisplayEvents,
  loadDanmakuWindowState,
  type DanmakuDisplayEvent,
} from '../services/danmakuDisplay'

const items = ref<DanmakuDisplayEvent[]>([])
const failedImageURLs = ref(new Set<string>())
const settings = computed(() => danmakuDisplaySettings.value)
let unsubscribeEvents: (() => void) | undefined
let unsubscribeSettings: (() => void) | undefined
let unsubscribeWindowState: (() => void) | undefined
let styleElement: HTMLStyleElement | undefined
let refreshing = false
let expiryTimer: ReturnType<typeof setTimeout> | undefined

const platformNames: Record<string, string> = { bilibili: 'B站', kuaishou: '快手', huya: '虎牙', douyin: '抖音' }
const eventNames: Record<string, string> = {
  danmaku: '弹幕', gift: '礼物', super_chat: '醒目留言',
  guard: '上舰', follow: '关注', like: '点赞', welcome: '进场', entry: '进场', share: '分享',
}
const visibleItems = computed(() => items.value.slice(-40))

type ContentPart =
  | { kind: 'text'; text: string }
  | { kind: 'image'; text: string; url: string; cacheURL?: string; width: number; height: number }

function contentParts(event: DanmakuDisplayEvent['event']): ContentPart[] {
  const mappings = (event.emoticons ?? []).filter(item => item.text && item.url)
  if (mappings.length === 0) return [{ kind: 'text', text: event.content }]
  const ordered = [...mappings].sort((a, b) => b.text.length - a.text.length)
  const escaped = ordered.map(item => item.text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  const pattern = new RegExp(escaped.join('|'), 'g')
  const parts: ContentPart[] = []
  let cursor = 0
  for (const match of event.content.matchAll(pattern)) {
    const index = match.index ?? 0
    if (index > cursor) parts.push({ kind: 'text', text: event.content.slice(cursor, index) })
    const token = ordered.find(item => item.text === match[0])
    if (token) parts.push({ kind: 'image', text: token.text, url: token.url, cacheURL: token.cache_url, width: token.width ?? 0, height: token.height ?? 0 })
    cursor = index + match[0].length
  }
  if (cursor < event.content.length) parts.push({ kind: 'text', text: event.content.slice(cursor) })
  return parts.length > 0 ? parts : [{ kind: 'text', text: event.content }]
}

function guardLabel(level?: number) {
  const labels = ['', '总督', '提督', '舰长']
  return labels[level ?? 0] ?? '舰队'
}

async function refresh() {
  if (refreshing) return
  refreshing = true
  try {
    items.value = await loadDanmakuDisplayEvents()
  } finally {
    refreshing = false
  }
}

// Schedule only the next visible-event/highlight expiry; this is a one-shot UI
// timer, not a backend poll or a repeated Binding request.
function scheduleExpiry() {
  if (expiryTimer) clearTimeout(expiryTimer)
  expiryTimer = undefined
  if (!settings.value) return
  const durationMs = Math.max(0, Number(settings.value.display_duration_seconds)) * 1000
  const deadlines = items.value.flatMap(item => [
    item.event.timestamp + durationMs,
    item.highlight_until ?? Number.POSITIVE_INFINITY,
  ])
  const nextDeadline = Math.min(...deadlines)
  if (!Number.isFinite(nextDeadline)) return
  expiryTimer = setTimeout(() => {
    const keepAfter = Date.now() - durationMs
    items.value = items.value
      .filter(item => item.event.timestamp >= keepAfter)
      .map(item => ({ ...item }))
    scheduleExpiry()
  }, Math.max(0, nextDeadline - Date.now()))
}

watch(danmakuDisplaySettings, value => {
  if (styleElement) styleElement.textContent = value?.custom_css ?? ''
}, { deep: true })

function imageSource(part: Extract<ContentPart, { kind: 'image' }>) {
  return part.cacheURL && !failedImageURLs.value.has(part.cacheURL) ? part.cacheURL : part.url
}

function markImageFailed(url: string) {
  failedImageURLs.value = new Set(failedImageURLs.value).add(url)
}

function giftImageSource(event: DanmakuDisplayEvent['event']) {
  const gift = event as typeof event & { gift_animation_url?: string; gift_animation_cache_url?: string }
  if (gift.gift_animation_cache_url && !failedImageURLs.value.has(gift.gift_animation_cache_url)) return gift.gift_animation_cache_url
  if (gift.gift_animation_url && !failedImageURLs.value.has(gift.gift_animation_url)) return gift.gift_animation_url
  return event.gift_image_cache_url && !failedImageURLs.value.has(event.gift_image_cache_url)
    ? event.gift_image_cache_url
    : event.gift_image_url
}

function markGiftImageFailed(event: DanmakuDisplayEvent['event']) {
  const url = giftImageSource(event)
  if (url) markImageFailed(url)
}

function formatTime(timestamp: number) {
  return new Date(timestamp).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function formatAmount(amount?: number) {
  return Number(amount ?? 0).toFixed(2)
}

let resizeStartX = 0
let resizeStartY = 0
let startWidth = 0
let startHeight = 0
async function beginResize(event: PointerEvent) {
  if (event.button !== 0) return
  event.preventDefault()
  const size = await WailsWindow.Size()
  resizeStartX = event.screenX
  resizeStartY = event.screenY
  startWidth = size.width
  startHeight = size.height
  const move = (next: PointerEvent) => {
    void WailsWindow.SetSize(
      Math.max(420, startWidth + next.screenX - resizeStartX),
      Math.max(180, startHeight + next.screenY - resizeStartY),
    )
  }
  const stop = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', stop)
    window.removeEventListener('pointercancel', stop)
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', stop, { once: true })
  window.addEventListener('pointercancel', stop, { once: true })
}

onMounted(async () => {
  document.documentElement.style.background = 'transparent'
  document.body.style.background = 'transparent'
  const root = document.getElementById('app')
  if (root) root.style.background = 'transparent'
  styleElement = document.createElement('style')
  styleElement.dataset.role = 'danmaku-custom-style'
  document.head.appendChild(styleElement)
  unsubscribeEvents = Events.On('danmaku:events', event => { items.value = event.data as DanmakuDisplayEvent[]; scheduleExpiry() })
  unsubscribeSettings = Events.On('danmaku:settings', event => { danmakuDisplaySettings.value = event.data as typeof danmakuDisplaySettings.value; scheduleExpiry() })
  unsubscribeWindowState = Events.On('danmaku:window-state', event => { danmakuWindowState.value = event.data as typeof danmakuWindowState.value })
  await Promise.all([loadDanmakuDisplaySettings(), loadDanmakuWindowState()])
  await refresh()
  scheduleExpiry()
})
onUnmounted(() => {
  unsubscribeEvents?.()
  unsubscribeSettings?.()
  unsubscribeWindowState?.()
  if (expiryTimer) clearTimeout(expiryTimer)
  styleElement?.remove()
})
</script>

<template>
  <main class="danmaku-overlay" :class="{ pinned: danmakuWindowState.is_pinned }">
    <div class="message-list">
      <article
        v-for="item in visibleItems"
        :key="item.event.id"
        class="message"
        :class="{ highlighted: (item.highlight_until ?? 0) > Date.now(), gift: item.event.type === 'gift' }"
      >
        <img v-if="settings?.show_avatar && item.event.avatar" class="avatar" :src="item.event.avatar" alt="" />
        <div class="message-body">
          <div class="message-meta">
            <span v-if="settings?.show_platform_badge" class="platform-badge">{{ platformNames[item.event.platform_id] ?? item.event.platform_id }}</span>
            <strong class="username">{{ item.event.user_name }}</strong>
            <span v-if="settings?.show_moderator_badge && item.event.is_moderator" class="identity-badge moderator-badge">房管</span>
            <span v-if="settings?.show_noble_badge && (item.event.guard_level ?? 0) > 0" class="identity-badge guard-badge">{{ guardLabel(item.event.guard_level) }}</span>
            <span v-if="settings?.show_fan_medal && item.event.fan_medal_name" class="identity-badge medal-badge">{{ item.event.fan_medal_name }} {{ item.event.fan_medal_level }}</span>
            <span v-if="settings?.show_user_level && (item.event.user_level ?? 0) > 0" class="identity-badge level-badge">UL {{ item.event.user_level }}</span>
            <span class="event-type">{{ eventNames[item.event.type] ?? item.event.type }}</span>
            <time>{{ formatTime(item.event.timestamp) }}</time>
          </div>
          <img
            v-if="settings?.show_gift_image && item.event.type === 'gift' && item.event.gift_image_url && !failedImageURLs.has(item.event.gift_image_url)"
            class="gift-image"
            :src="giftImageSource(item.event)"
            alt=""
            referrerpolicy="no-referrer"
            @error="markGiftImageFailed(item.event)"
          />
          <span v-else-if="settings?.show_gift_image && item.event.type === 'gift' && item.event.gift_image_url && failedImageURLs.has(item.event.gift_image_url)" class="gift-image-fallback">{{ item.event.gift_name || '礼物图片加载失败' }}</span>
          <div class="message-content" :style="{ fontSize: `${settings?.font_size ?? 24}px` }">
            <template v-for="(part, index) in contentParts(item.event)" :key="index">
              <img
                v-if="part.kind === 'image' && !failedImageURLs.has(part.url)"
                class="danmaku-emoticon"
                :src="imageSource(part)"
                :alt="part.text"
                :title="part.text"
                referrerpolicy="no-referrer"
                :style="{ width: part.width > 0 ? `${part.width}px` : '1.4em', height: part.height > 0 ? `${part.height}px` : '1.4em' }"
                @error="markImageFailed(imageSource(part))"
              />
              <span v-else>{{ part.text }}</span>
            </template>
          </div>
          <div v-if="item.event.type === 'super_chat' || (item.event.type === 'guard' && (item.event.amount ?? 0) > 0)" class="event-details">
            <span v-if="(item.event.amount ?? 0) > 0" class="event-amount">¥{{ formatAmount(item.event.amount) }}</span>
            <span v-if="item.event.type === 'super_chat' && (item.event.duration ?? 0) > 0" class="event-duration">展示 {{ item.event.duration }} 秒</span>
          </div>
        </div>
      </article>
    </div>
    <div class="resize-handle" title="拖动调整窗口大小" @pointerdown="beginResize"></div>
  </main>
</template>

<style scoped>
:global(html), :global(body), :global(#app) { width:100%; height:100%; margin:0; overflow:hidden; background:transparent !important; }
.danmaku-overlay { --wails-draggable:drag; position:relative; box-sizing:border-box; width:100%; height:100%; overflow:hidden; padding:8px 10px; border:1px solid #8d99b6; border-radius:8px; background:transparent; color:#f2f4fa; font-family:Inter,"Segoe UI","Microsoft YaHei",sans-serif; text-shadow:0 1px 3px #000b; }
.danmaku-overlay.pinned { border:0 !important; outline:0 !important; box-shadow:none !important; border-radius:0; padding:8px 10px; }
.message-list { display:flex; flex-direction:column; justify-content:flex-end; align-items:flex-start; gap:4px; width:100%; height:100%; overflow:hidden; }
.message { display:flex; align-items:flex-start; gap:10px; max-width:100%; padding:4px 8px; border:1px solid #ffffff20; border-radius:10px; background:#111722c9; backdrop-filter:blur(8px); }
.message.highlighted { border-color:#e6b75b; background:#44351bcf; }
.avatar { width:32px; height:32px; flex:0 0 32px; border-radius:50%; object-fit:cover; }
.message-body { min-width:0; }
.message-meta { display:flex; align-items:center; flex-wrap:wrap; gap:7px; font-size:12px; color:#d3d9e8; }
.username { color:#aebaff; font-size:13px; }
.identity-badge { padding:1px 5px; border:1px solid transparent; border-radius:4px; font-size:10px; line-height:1.5; }
.moderator-badge { background:#245c48; color:#b9f4d7; }
.guard-badge { background:#61452d; color:#ffe0a8; }
.medal-badge { background:#573d38; color:#ffe0ca; }
.level-badge { background:#39445e; color:#d9e2ff; }
.gift-image-fallback { display:inline-block; margin-top:5px; color:#d3d9e8; font-size:12px; }
.gift-image { display:block; max-width:72px; max-height:72px; object-fit:contain; margin-top:5px; }
.danmaku-emoticon { display:inline-block; max-width:3em; max-height:2em; margin:0 2px; object-fit:contain; vertical-align:middle; }
.platform-badge { padding:1px 5px; border-radius:4px; background:#46568b; color:#e8ecff; font-size:10px; }
.event-type,time { color:#aab3c6; font-size:11px; }
.event-details { display:flex; flex-wrap:wrap; align-items:center; gap:7px; margin-top:4px; font-size:12px; }
.event-amount { color:#ffd98a; font-weight:700; }
.event-duration { color:#d3d9e8; }
.message-content { margin-top:2px; overflow-wrap:anywhere; white-space:pre-wrap; line-height:1.4; }
.empty-state { padding:10px 14px; border-radius:8px; background:#111722a8; color:#d2d8e6; font-size:18px; }
.resize-handle { --wails-draggable:no-drag; position:absolute; right:0; bottom:0; width:22px; height:22px; cursor:nwse-resize; background:linear-gradient(135deg,transparent 48%,#aab5d877 50%,#aab5d877 56%,transparent 58%,transparent 68%,#aab5d877 70%,#aab5d877 76%,transparent 78%); }
.danmaku-overlay.pinned .resize-handle { display:none; }
</style>
