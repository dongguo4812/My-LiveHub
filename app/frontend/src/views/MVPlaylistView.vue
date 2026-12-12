<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useRouter } from 'vue-router'
import { VideoPlay, VideoPause } from '@element-plus/icons-vue'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

type MVItem = Awaited<ReturnType<typeof MVService.SearchMV>>['items'][number]
type PlaybackState = { currentId?: string; currentIndex?: number; playing?: boolean }
const STORAGE_KEY = 'mylivehub.mv.playlist'
const PLAYBACK_KEY = 'mylivehub.mv.playback'
const router = useRouter()
const items = ref<MVItem[]>([])
const currentIndex = ref(-1)
const playing = ref(false)

function readPlaylist() {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    const parsed = raw ? JSON.parse(raw) : []
    items.value = Array.isArray(parsed) ? parsed.filter(item => item && typeof item.id === 'string') : []
    const stateRaw = localStorage.getItem(PLAYBACK_KEY)
    const state = stateRaw ? JSON.parse(stateRaw) as PlaybackState : {}
    const byId = state.currentId ? items.value.findIndex(item => item.id === state.currentId) : -1
    const index = state.currentIndex
    currentIndex.value = byId >= 0 ? byId : Number.isInteger(index) && index! >= 0 && index! < items.value.length ? index! : -1
    playing.value = state.playing === true
  } catch {
    items.value = []
    currentIndex.value = -1
    playing.value = false
  }
}
function syncPlaylist(event: StorageEvent) {
  if (event.key === STORAGE_KEY || event.key === PLAYBACK_KEY) readPlaylist()
}
function playlistRowClassName({ row }: { row: MVItem }): string {
  return row.id === items.value[currentIndex.value]?.id ? 'is-current-track' : ''
}
function playAt(index: number) {
  const item = items.value[index]
  if (!item) return
  try {
    localStorage.setItem(PLAYBACK_KEY, JSON.stringify({ currentId: item.id, currentIndex: index, playing: true, updatedAt: Date.now() }))
    readPlaylist()
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : String(reason))
    return
  }
  void MVService.OpenMVPlayerWindow(item.id, item.title, item.artist ?? '', item.cover_url ?? '', JSON.stringify(items.value), index)
    .catch((reason: unknown) => ElMessage.error(reason instanceof Error ? reason.message : String(reason)))
}
function sendPlayerCommand(command: 'play' | 'pause' | 'previous' | 'next') {
  if (command === 'play' && currentIndex.value < 0) {
    if (items.value.length) playAt(0)
    return
  }
  localStorage.setItem('mylivehub.mv.player.command', JSON.stringify({ command, at: Date.now() }))
}
onMounted(() => {
  readPlaylist()
  window.addEventListener('storage', syncPlaylist)
  window.addEventListener('focus', readPlaylist)
})
onUnmounted(() => {
  window.removeEventListener('storage', syncPlaylist)
  window.removeEventListener('focus', readPlaylist)
})
</script>

<template>
  <section class="mv-playlist-page">
    <header class="page-heading">
      <div><p class="eyebrow">NETEASE MUSIC VIDEO</p><h2>播放列表</h2><p class="description">当前播放队列会自动同步到这里。</p></div>
      <el-button @click="router.push('/mv')">返回 MV 首页</el-button>
    </header>
    <div class="playback-controls">
      <el-button circle :disabled="!items.length || currentIndex <= 0" aria-label="上一首" title="上一首" @click="sendPlayerCommand('previous')">|◀</el-button>
      <el-button type="primary" circle :disabled="!items.length" aria-label="播放" title="播放" @click="sendPlayerCommand('play')"><el-icon><VideoPlay /></el-icon></el-button>
      <el-button circle :disabled="!items.length || !playing" aria-label="暂停" title="暂停" @click="sendPlayerCommand('pause')"><el-icon><VideoPause /></el-icon></el-button>
      <el-button circle :disabled="!items.length || currentIndex < 0 || currentIndex >= items.length - 1" aria-label="下一首" title="下一首" @click="sendPlayerCommand('next')">▶|</el-button>
      <span>{{ items.length }} 首 MV</span>
    </div>
    <el-empty v-if="!items.length" description="当前没有播放队列，请先在 MV 首页点击播放。" />
    <el-table v-else :data="items" row-key="id" class="playlist-table" :row-class-name="playlistRowClassName">
      <el-table-column label="#" width="64">
        <template #default="{ $index }"><span>{{ $index + 1 }}</span></template>
      </el-table-column>
      <el-table-column label="MV" min-width="280">
        <template #default="{ row, $index }">
          <button class="track-cell" @click="playAt($index)">
            <el-image :src="row.cover_url" fit="cover"><template #error><div class="cover-fallback">MV</div></template></el-image>
            <span><strong>{{ row.title }}</strong><small>{{ row.artist || '未知歌手' }}</small></span>
            <el-tag v-if="$index === currentIndex" size="small" type="success">{{ playing ? '正在播放' : '当前播放' }}</el-tag>
          </button>
        </template>
      </el-table-column>
      <el-table-column label="时长" width="100"><template #default="{ row }">{{ Math.floor((row.duration_ms || 0) / 60000) }}:{{ String(Math.floor(((row.duration_ms || 0) % 60000) / 1000)).padStart(2, '0') }}</template></el-table-column>
      <el-table-column label="操作" width="90" align="right"><template #default="{ $index }"><el-button link type="primary" @click="playAt($index)">播放</el-button></template></el-table-column>
    </el-table>
  </section>
</template>

<style scoped>
.mv-playlist-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.page-heading h2{margin:0;font-size:26px}.eyebrow{margin:0 0 6px;color:var(--el-color-primary);font-size:11px;letter-spacing:1.4px}.description{margin:8px 0 0;color:var(--el-text-color-secondary)}.playback-controls{display:flex;align-items:center;gap:10px;padding:14px 16px;border:1px solid var(--el-border-color);border-radius:8px}.playback-controls span{margin-left:auto;color:var(--el-text-color-secondary);font-size:13px}.track-cell{display:flex;align-items:center;gap:12px;width:100%;padding:0;border:0;background:transparent;text-align:left;cursor:pointer}.track-cell :deep(.el-image){flex:none;width:104px;height:58px;border-radius:4px;background:var(--el-fill-color-light)}.track-cell>span{display:flex;min-width:0;flex-direction:column;gap:5px}.track-cell strong{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.track-cell small{color:var(--el-text-color-secondary)}.cover-fallback{display:grid;width:100%;height:100%;place-items:center}.playlist-table :deep(.is-current-track td){background:var(--el-color-primary-light-9)}@media(max-width:700px){.page-heading{align-items:flex-start;flex-direction:column}}
</style>