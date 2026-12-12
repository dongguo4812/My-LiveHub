<script setup lang="ts">
import { computed, onActivated, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Star, VideoPlay, Plus } from '@element-plus/icons-vue'
import * as MVService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/mvservice.js'

defineOptions({ name: 'MVView' })

type MVItem = Awaited<ReturnType<typeof MVService.SearchMV>>['items'][number]
type Category = 'all' | 'exclusive' | 'top'

const router = useRouter()
const PLAYLIST_KEY = 'mylivehub.mv.playlist'

function addToPlaylist(item: MVItem) {
  try {
    const raw = localStorage.getItem(PLAYLIST_KEY)
    const queue = raw ? JSON.parse(raw) as MVItem[] : []
    if (queue.some(entry => entry.id === item.id)) { ElMessage.info('该 MV 已在播放列表中'); return }
    queue.push(item)
    localStorage.setItem(PLAYLIST_KEY, JSON.stringify(queue))
    ElMessage.success('已加入播放列表')
  } catch (reason) { ElMessage.error(reason instanceof Error ? reason.message : String(reason)) }
}
const status = ref<Awaited<ReturnType<typeof MVService.GetMVStatus>> | null>(null)
const items = ref<MVItem[]>([])
const keyword = ref('')
const loading = ref(false)
const searching = ref(false)
const activeCategory = ref<Category>('all')
const selectedArea = ref('全部')
const selectedType = ref('全部')
const selectedOrder = ref('上升最快')
const error = ref('')
const pageSize = 30
const page = ref(1)
const total = ref(0)
const categoryTotals = ref<Record<Category, number>>({ all: 0, exclusive: 0, top: 0 })
const categoryTotalKnown = ref<Record<Category, boolean>>({ all: false, exclusive: false, top: false })
const searchTotal = ref(0)
const searchTotalKnown = ref(false)
const totalKnown = computed(() => searching.value ? searchTotalKnown.value : categoryTotalKnown.value[activeCategory.value])
let lastSearchKeyword = ''
const categoryPages = ref<Record<Category, number>>({
  all: 1, exclusive: 1, top: 1,
})

const areas = ['全部', '内地', '港台', '欧美', '日本', '韩国']
const types = ['全部', '官方版', '现场版']
const orders = ['上升最快', '最热', '最新']

const categories: { label: string; value: Category }[] = [
  { label: '全部 MV', value: 'all' },
  { label: '排行榜', value: 'top' },
  { label: '网易出品', value: 'exclusive' },
]

function resolvePageTotal(reportedTotal: number, offset: number, count: number) {
  // When NetEase omits total, keep one provisional next page internally so
  // the user can continue. This estimate must never be presented as a real total.
  if (reportedTotal > offset + count) return reportedTotal
  return offset + count + (count === pageSize ? 1 : 0)
}

function updateCategoryTotal(category: Category, reportedTotal: number, offset: number, count: number) {
  // NetEase may return an inconsistent count on later pages (for example,
  // 5000 on page 1 and 61 on page 2). Never let a later response shrink the
  // total for the same category; only an empty-page probe may cap it.
  if (reportedTotal > 0) categoryTotalKnown.value[category] = true
  const resolved = Math.max(reportedTotal, resolvePageTotal(reportedTotal, offset, count), offset + count)
  categoryTotals.value[category] = Math.max(categoryTotals.value[category], resolved)
  total.value = categoryTotals.value[category]
}

function formatDuration(value: number) {
  const seconds = Math.max(0, Math.floor((value || 0) / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

async function refreshStatus() {
  try {
    status.value = await MVService.GetMVStatus()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  }
}

async function loadCategory(category = activeCategory.value, targetPage = categoryPages.value[category]) {
  if (!status.value?.running) return
  loading.value = true
  searching.value = false
  error.value = ''
  activeCategory.value = category
  page.value = Math.max(1, targetPage)
  categoryPages.value[category] = page.value
  try {
    const offset = (page.value - 1) * pageSize
    let result
    switch (category) {
      case 'exclusive':
        result = await MVService.ListExclusiveMV(pageSize, offset)
        items.value = result.items ?? []
        updateCategoryTotal(category, result.total, offset, items.value.length)
        break
      case 'top':
        result = await MVService.ListTopMV('全部', pageSize, offset)
        items.value = result.items ?? []
        updateCategoryTotal(category, result.total, offset, items.value.length)
        break
      case 'all':
        result = await MVService.ListAllMV(selectedArea.value, selectedType.value, selectedOrder.value, pageSize, offset)
        items.value = result.items ?? []
        updateCategoryTotal(category, result.total, offset, items.value.length)
        break
      default:
        // /mv/first has no offset parameter. Use /mv/all with the "latest"
        // sort so every page is fetched from the server.
        result = await MVService.ListAllMV('全部', '全部', '最新', pageSize, offset)
        items.value = result.items ?? []
        updateCategoryTotal(category, result.total, offset, items.value.length)
    }
    if (items.value.length === 0 && page.value > 1) {
      const emptyPage = page.value
      const previousPage = emptyPage - 1
      await loadCategory(category, previousPage)
      // The requested page was empty: prevent the pagination control from
      // offering it again when the API does not provide a total count.
      total.value = previousPage * pageSize
      categoryTotals.value[category] = total.value
      return
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
    items.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function handleCategoryChange(value: string) {
  void loadCategory(value as Category)
}

function handleFilterChange() {
  page.value = 1
  categoryPages.value.all = 1
  categoryTotals.value.all = 0
  categoryTotalKnown.value.all = false
  void loadCategory('all', 1)
}

async function search(targetPage = 1) {
  if (!status.value?.running) return
  if (!keyword.value.trim()) {
    await loadCategory()
    return
  }
  loading.value = true
  searching.value = true
  page.value = Math.max(1, targetPage)
  error.value = ''
  const normalizedKeyword = keyword.value.trim()
  if (normalizedKeyword !== lastSearchKeyword) {
    lastSearchKeyword = normalizedKeyword
    searchTotal.value = 0
    searchTotalKnown.value = false
    page.value = 1
  }
  try {
    const offset = (page.value - 1) * pageSize
    const result = await MVService.SearchMV(normalizedKeyword, pageSize, offset)
    items.value = result.items ?? []
    if (result.total > 0) searchTotalKnown.value = true
    searchTotal.value = Math.max(searchTotal.value, result.total, resolvePageTotal(result.total, offset, items.value.length), offset + items.value.length)
    total.value = searchTotal.value
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
    items.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function handlePageChange(value: number) {
  if (searching.value) void search(value)
  else void loadCategory(activeCategory.value, value)
}

function openPlayer(item: MVItem) {
  const queue = JSON.stringify(items.value)
  const queueIndex = Math.max(0, items.value.findIndex(value => value.id === item.id))
  void MVService.OpenMVPlayerWindow(item.id, item.title, item.artist ?? '', item.cover_url ?? '', queue, queueIndex)
    .catch((reason: unknown) => ElMessage.error(reason instanceof Error ? reason.message : String(reason)))
}

async function addFavorite(item: MVItem) {
  try {
    await MVService.ToggleMVFavorite(item, true)
    ElMessage.success(status.value?.logged_in ? '已收藏到网易云音乐' : '已添加到本地收藏')
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : String(reason))
  }
}

onActivated(async () => {
  // MVView is cached by the app shell; onMounted does not run again after
  // returning from the Modules page, so refresh lifecycle state on activation.
  await refreshStatus()
  if (status.value?.running && items.value.length === 0) await loadCategory('all')
})
</script>

<template>
  <section class="mv-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">NETEASE MUSIC VIDEO</p>
        <h2>MV</h2>
        <p class="description">搜索、发现和播放网易云音乐 MV。</p>
      </div>
      <el-button @click="router.push('/mv/playlist')">播放列表</el-button>
      <el-button @click="router.push('/mv/favorites')">
        <el-icon><Star /></el-icon>
        我的收藏
      </el-button>
    </header>

    <el-alert v-if="!status?.running" title="MV 模块尚未启动" description="请先在功能模块中启动 MV 服务。" type="warning" :closable="false" show-icon>
      <template #default><el-button size="small" type="primary" @click="router.push('/modules')">前往功能模块</el-button></template>
    </el-alert>

    <template v-else>
      <div class="mv-search">
        <el-input v-model="keyword" clearable size="large" placeholder="搜索 MV 名称或歌手" @keyup.enter="search" @clear="loadCategory()" />
        <el-button type="primary" size="large" :loading="loading && searching" @click="search">搜索</el-button>
      </div>

      <el-tabs v-if="!searching" v-model="activeCategory" @tab-change="handleCategoryChange">
        <el-tab-pane v-for="category in categories" :key="category.value" :label="category.label" :name="category.value" />
      </el-tabs>
      <div v-if="!searching && activeCategory === 'all'" class="mv-filters">
        <span>地区</span>
        <el-select v-model="selectedArea" aria-label="MV 地区筛选" @change="handleFilterChange">
          <el-option v-for="area in areas" :key="area" :label="area" :value="area" />
        </el-select>
        <span>类型</span>
        <el-select v-model="selectedType" aria-label="MV 类型筛选" @change="handleFilterChange">
          <el-option v-for="type in types" :key="type" :label="type" :value="type" />
        </el-select>
        <span>排序</span>
        <el-select v-model="selectedOrder" aria-label="MV 排序方式" @change="handleFilterChange">
          <el-option v-for="order in orders" :key="order" :label="order" :value="order" />
        </el-select>
      </div>
      <div v-else class="search-heading">
        <strong>搜索结果</strong>
        <el-button link type="primary" @click="keyword = ''; loadCategory('all')">返回全部 MV</el-button>
      </div>

      <el-alert v-if="error" :title="error" type="error" :closable="true" show-icon @close="error = ''" />
      <div v-loading="loading" class="mv-grid">
        <el-card v-for="item in items" :key="item.id" class="mv-card" shadow="hover" :body-style="{ padding: '0' }">
          <button class="mv-cover" @click="openPlayer(item)">
            <el-image :src="item.cover_url" fit="cover">
              <template #error><div class="cover-placeholder">MV</div></template>
            </el-image>
            <span class="cover-duration">{{ formatDuration(item.duration_ms ?? 0) }}</span>
            <span class="cover-play"><el-icon><VideoPlay /></el-icon></span>
          </button>
          <div class="mv-card-content">
            <strong :title="item.title">{{ item.title }}</strong>
            <span>{{ item.artist || '未知歌手' }}</span>
            <div class="mv-card-actions">
              <el-button link type="primary" @click="openPlayer(item)">播放</el-button>
              <el-button link @click="addToPlaylist(item)"><el-icon><Plus /></el-icon>加入列表</el-button>
              <el-button link @click="addFavorite(item)">收藏</el-button>
            </div>
          </div>
        </el-card>
      </div>
      <el-empty v-if="!loading && !items.length && !error" description="没有找到 MV" />
      <div v-if="total > pageSize" class="mv-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :total="total"
          :layout="totalKnown ? 'prev, pager, next, total' : 'prev, pager, next'"
          :disabled="loading"
          @current-change="handlePageChange"
        />
      </div>
    </template>
  </section>
</template>

<style scoped>
.mv-page{display:flex;flex-direction:column;gap:18px}.page-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.page-heading h2{margin:0;font-size:26px}.eyebrow{margin:0 0 6px;color:var(--el-color-primary);font-size:11px;letter-spacing:1.4px}.description{margin:8px 0 0;color:var(--el-text-color-secondary)}.mv-search{display:flex;gap:10px;max-width:760px}.mv-filters{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.mv-filters>span{color:var(--el-text-color-secondary);font-size:13px}.mv-filters :deep(.el-select){width:150px}.mv-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:16px;min-height:180px}.mv-card{min-width:0;overflow:hidden}.mv-cover{position:relative;display:block;width:100%;padding:0;border:0;background:var(--el-fill-color-light);cursor:pointer;aspect-ratio:16/9}.mv-cover :deep(.el-image){width:100%;height:100%}.cover-placeholder{display:grid;place-items:center;width:100%;height:100%;color:var(--el-text-color-secondary);font-size:28px}.cover-duration{position:absolute;right:8px;bottom:8px;padding:2px 6px;border-radius:4px;background:#000a;color:#fff;font-size:11px}.cover-play{position:absolute;inset:0;display:grid;place-items:center;background:#0005;color:white;font-size:34px;opacity:0;transition:opacity .15s}.mv-cover:hover .cover-play{opacity:1}.mv-card-content{display:flex;flex-direction:column;gap:6px;padding:12px}.mv-card-content strong{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.mv-card-content>span{overflow:hidden;color:var(--el-text-color-secondary);font-size:12px;text-overflow:ellipsis;white-space:nowrap}.mv-card-actions{display:flex;justify-content:space-between;margin-top:2px}.search-heading{display:flex;align-items:center;justify-content:space-between}.mv-pagination{display:flex;justify-content:center;padding:8px 0}
</style>
