<script setup lang="ts">
import { onActivated, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh, VideoPlay } from '@element-plus/icons-vue'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

defineOptions({ name: 'MVFavoritesView' })

type Favorite = Awaited<ReturnType<typeof MVService.ListMVFavorites>>['items'][number]
type LoginSession = Awaited<ReturnType<typeof MVService.BeginNetEaseLogin>>

const router = useRouter()
const status = ref<Awaited<ReturnType<typeof MVService.GetMVStatus>> | null>(null)
const favorites = ref<Favorite[]>([])
const source = ref('local')
const loading = ref(false)
const error = ref('')
const loginVisible = ref(false)
const loginSession = ref<LoginSession | null>(null)
const loginMessage = ref('')
const loginBusy = ref(false)
let pollTimer: ReturnType<typeof setInterval> | undefined

function stopPolling() {
  if (pollTimer) clearInterval(pollTimer)
  pollTimer = undefined
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    status.value = await MVService.GetMVStatus()
    if (!status.value.running) {
      favorites.value = []
      return
    }
    const collected: Favorite[] = []
    let offset = 0
    while (true) {
      const result = await MVService.ListMVFavorites(100, offset)
      source.value = result.source
      const batch = result.items ?? []
      collected.push(...batch)
      // Local storage already returns its complete collection. The remote
      // endpoint is offset-paginated, so continue until its final short page.
      if (result.source !== 'netease' || batch.length < 100) break
      offset += batch.length
      if (offset >= 10000) break
    }
    favorites.value = collected
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    loading.value = false
  }
}

function openPlayer(item: Favorite, startIndex = favorites.value.findIndex(value => value.id === item.id)) {
  const queueIndex = Math.max(0, startIndex)
  const queue = JSON.stringify(favorites.value)
  try {
    localStorage.setItem('mylivehub.mv.playlist', queue)
    localStorage.setItem('mylivehub.mv.playback', JSON.stringify({
      currentId: item.id,
      currentIndex: queueIndex,
      playing: true,
      updatedAt: Date.now(),
    }))
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : String(reason))
    return
  }
  void MVService.OpenMVPlayerWindow(
    item.id, item.title, item.artist ?? '', item.cover_url ?? '',
    queue, queueIndex,
  ).catch((reason: unknown) => ElMessage.error(reason instanceof Error ? reason.message : String(reason)))
}

function playAllFavorites() {
  if (favorites.value.length === 0) return
  openPlayer(favorites.value[0], 0)
}

async function removeFavorite(item: Favorite) {
  try {
    await MVService.ToggleMVFavorite({
      id: item.id,
      title: item.title,
      artist: item.artist ?? '',
      cover_url: item.cover_url ?? '',
      duration_ms: item.duration_ms ?? 0,
    }, false)
    ElMessage.success(source.value === 'netease' ? '已从网易云收藏中移除' : '已从本地收藏中移除')
    await refresh()
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : String(reason))
  }
}

async function beginLogin() {
  if (loginBusy.value) return
  loginBusy.value = true
  error.value = ''
  try {
    loginSession.value = await MVService.BeginNetEaseLogin()
    loginMessage.value = '请使用网易云音乐手机客户端扫码'
    loginVisible.value = true
    stopPolling()
    pollTimer = setInterval(() => { void pollLogin() }, 2000)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    loginBusy.value = false
  }
}

async function pollLogin() {
  if (!loginSession.value) return
  try {
    const result = await MVService.PollNetEaseLogin(loginSession.value.id)
    loginMessage.value = result.message || ''
    if (result.status === 'success') {
      stopPolling()
      loginVisible.value = false
      ElMessage.success('网易云音乐登录成功')
      await refresh()
    } else if (result.status === 'expired') {
      stopPolling()
    }
  } catch (reason) {
    stopPolling()
    loginMessage.value = reason instanceof Error ? reason.message : String(reason)
  }
}

function closeLogin() {
  stopPolling()
  loginVisible.value = false
  loginSession.value = null
}

async function logout() {
  try {
    await ElMessageBox.confirm('退出网易云登录后，将切回 My-LiveHub 本地收藏。远程收藏不会导入或删除，本地收藏也不会改变。', '退出网易云登录', {
      type: 'warning',
      confirmButtonText: '退出登录',
      cancelButtonText: '取消',
    })
    await MVService.LogoutNetEase()
    ElMessage.success('已退出网易云登录，已切回本地收藏')
    await refresh()
  } catch (reason) {
    if (reason !== 'cancel' && reason !== 'close') ElMessage.error(reason instanceof Error ? reason.message : String(reason))
  }
}

onActivated(() => { void refresh() })
onUnmounted(stopPolling)
</script>

<template>
  <section class="mv-favorites-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">MV LIBRARY</p>
        <h2>我的收藏</h2>
        <p class="description">本地收藏与网易云远程收藏独立保存，登录和退出不会互相覆盖。</p>
      </div>
      <el-button @click="router.push('/mv')">返回 MV 首页</el-button>
    </header>

    <el-alert v-if="!status?.running" title="MV 模块尚未启动" description="请先在功能模块中启动 MV 服务。" type="warning" :closable="false" show-icon>
      <template #default><el-button size="small" type="primary" @click="router.push('/modules')">前往功能模块</el-button></template>
    </el-alert>

    <template v-else>
      <el-card shadow="never" class="account-card">
        <div class="account-row">
          <div>
            <strong>{{ status?.logged_in ? status.account_name : '未登录网易云音乐' }}</strong>
            <p>{{ source === 'netease' ? '当前展示网易云账号远程收藏' : '当前展示 My-LiveHub 本地收藏' }}</p>
          </div>
          <div class="account-actions">
            <el-tag :type="source === 'netease' ? 'success' : 'info'">{{ source === 'netease' ? '网易云收藏' : '本地收藏' }}</el-tag>
            <el-button v-if="status?.logged_in" type="danger" plain @click="logout">退出登录</el-button>
            <el-button v-else type="primary" :loading="loginBusy" @click="beginLogin">网易云扫码登录</el-button>
            <el-button :icon="Refresh" circle :loading="loading" aria-label="刷新收藏" @click="refresh" />
          </div>
        </div>
      </el-card>

      <el-alert v-if="error" :title="error" type="error" :closable="true" show-icon @close="error = ''" />
      <div class="favorite-list-heading">
        <strong>{{ favorites.length }} 个收藏</strong>
        <el-button type="primary" :disabled="loading || favorites.length === 0" @click="playAllFavorites">
          <el-icon><VideoPlay /></el-icon>
          全部播放
        </el-button>
      </div>
      <div v-loading="loading" class="favorite-grid">
        <el-card v-for="item in favorites" :key="item.id" class="favorite-card" shadow="hover" :body-style="{ padding: '0' }">
          <button class="favorite-cover" @click="openPlayer(item)">
            <el-image :src="item.cover_url" fit="cover">
              <template #error><div class="cover-placeholder">MV</div></template>
            </el-image>
            <span class="cover-play"><el-icon><VideoPlay /></el-icon></span>
          </button>
          <div class="favorite-copy">
            <strong :title="item.title">{{ item.title }}</strong>
            <span>{{ item.artist || '未知歌手' }}</span>
            <div class="favorite-actions">
              <el-button link type="primary" @click="openPlayer(item)">播放</el-button>
              <el-button link type="danger" @click="removeFavorite(item)">取消收藏</el-button>
            </div>
          </div>
        </el-card>
      </div>
      <el-empty v-if="!loading && !favorites.length && !error" :description="source === 'netease' ? '网易云收藏列表为空' : '本地还没有收藏 MV'" />
    </template>

    <el-dialog v-model="loginVisible" title="网易云音乐扫码登录" width="420px" :close-on-click-modal="false" @closed="closeLogin">
      <div class="qr-login">
        <el-image v-if="loginSession" :src="loginSession.qr_code_data_url" fit="contain" class="qr-image" />
        <p>{{ loginMessage }}</p>
        <small>请在网易云音乐手机客户端确认登录。二维码有效期约 3 分钟。</small>
      </div>
      <template #footer>
        <el-button @click="closeLogin">取消</el-button>
        <el-button type="primary" @click="beginLogin">重新生成二维码</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<style scoped>
.mv-favorites-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.page-heading h2{margin:0;font-size:26px}.eyebrow{margin:0 0 6px;color:var(--el-color-primary);font-size:11px;letter-spacing:1.4px}.description{margin:8px 0 0;color:var(--el-text-color-secondary)}.account-row{display:flex;align-items:center;justify-content:space-between;gap:18px}.account-row strong{font-size:16px}.account-row p{margin:6px 0 0;color:var(--el-text-color-secondary);font-size:13px}.account-actions{display:flex;align-items:center;gap:10px}.favorite-list-heading{display:flex;align-items:center;justify-content:space-between}.favorite-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:16px;min-height:160px}.favorite-card{min-width:0;overflow:hidden}.favorite-cover{position:relative;display:block;width:100%;padding:0;border:0;background:var(--el-fill-color-light);cursor:pointer;aspect-ratio:16/9}.favorite-cover :deep(.el-image){width:100%;height:100%}.cover-placeholder{display:grid;place-items:center;width:100%;height:100%;color:var(--el-text-color-secondary);font-size:28px}.cover-play{position:absolute;inset:0;display:grid;place-items:center;background:#0005;color:#fff;font-size:34px;opacity:0;transition:opacity .15s}.favorite-cover:hover .cover-play{opacity:1}.favorite-copy{display:flex;flex-direction:column;gap:6px;padding:12px}.favorite-copy strong{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.favorite-copy>span{color:var(--el-text-color-secondary);font-size:12px}.favorite-actions{display:flex;justify-content:space-between}.qr-login{display:flex;flex-direction:column;align-items:center;gap:12px;text-align:center}.qr-image{width:260px;height:260px}.qr-login p{margin:0;font-weight:600}.qr-login small{color:var(--el-text-color-secondary)}
</style>
