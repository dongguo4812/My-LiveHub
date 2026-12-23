<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { Events } from '@wailsio/runtime'
import { ElMessage } from 'element-plus'
import { connectPlatform, disconnectPlatform, platformActionError, platforms, platformsError, refreshPlatforms } from '../services/platforms'
import { bilibiliAccount, bilibiliAuthBusy, bilibiliAuthError, bilibiliCookieBusy, bilibiliLoginSession, bilibiliLoginStatus, logoutBilibili, pollBilibiliLogin, refreshBilibiliAccount, startBilibiliLogin, loginBilibiliWithCookie } from '../services/bilibiliAuth'
import { bilibiliSettings, bilibiliSettingsBusy, bilibiliSettingsError, loadBilibiliSettings, saveBilibiliRoomID } from '../services/bilibiliSettings'
import { kuaishouAccount, kuaishouAuthBusy, kuaishouAuthError, kuaishouLoginSession, kuaishouLoginStatus, logoutKuaishou, pollKuaishouLogin, refreshKuaishouAccount, startKuaishouLogin, captureKuaishouStreamInfo, kuaishouStreamInfo, kuaishouStreamCaptureBusy, kuaishouStreamCaptureError, setKuaishouAutoCaptureEnabled, refreshKuaishouAutoCaptureStreamInfo, refreshKuaishouAutoCaptureEnabled, kuaishouAutoCaptureEnabled } from '../services/kuaishouAuth'
import { kuaishouSettings, kuaishouSettingsBusy, kuaishouSettingsError, loadKuaishouSettings, saveKuaishouRoomID as saveKuaishouRoomIDValue } from '../services/kuaishouSettings'
import { huyaAccount, huyaAuthBusy, huyaAuthError, huyaLoginSession, huyaLoginStatus, logoutHuya, pollHuyaLogin, refreshHuyaAccount, startHuyaLogin } from '../services/huyaAuth'
import { huyaSettings, huyaSettingsBusy, huyaSettingsError, loadHuyaSettings, saveHuyaRoomID as saveHuyaRoomIDValue } from '../services/huyaSettings'

const busyPlatformID = ref('')
const browserCookie = ref('')
const roomID = ref(0)
const kuaishouRoomID = ref('')
const huyaRoomID = ref('')
const avatarLoadFailed = ref(false)
const kuaishouAvatarLoadFailed = ref(false)
const kuaishouAvatarSrc = computed(() => {
  const value = String(kuaishouAccount.value?.avatar ?? '').trim()
  if (!value) return ''
  if (value.startsWith('//')) return `https:${value}`
  if (value.startsWith('http://')) return value.replace(/^http:/, 'https:')
  return value
})
watch(kuaishouAvatarSrc, () => { kuaishouAvatarLoadFailed.value = false })
const avatarSrc = computed(() => {
  const value = String(bilibiliAccount.value?.avatar ?? '').trim()
  if (!value) return ''
  if (value.startsWith('//')) return `https:${value}`
  if (value.startsWith('http://')) return value.replace(/^http:/, 'https:')
  return value
})
watch(avatarSrc, () => { avatarLoadFailed.value = false })
const statusLabels: Record<string, string> = { disconnected:'未连接', connecting:'连接中', connected:'已连接', disconnecting:'断开中', failed:'连接失败' }
const statusTypes: Record<string, 'info'|'warning'|'success'|'danger'> = { disconnected:'info', connecting:'warning', connected:'success', disconnecting:'warning', failed:'danger' }
const liveStatusLabels: Record<string, string> = { live: '直播中', offline: '未开播', loop: '轮播中', unknown: '等待状态同步' }
const liveStatusTypes: Record<string, 'info'|'success'> = { live: 'success', offline: 'info', loop: 'info', unknown: 'info' }
let pollTimer: ReturnType<typeof setInterval> | undefined
let autoCaptureResultTimer: ReturnType<typeof setInterval> | undefined
let unsubscribePlatformStatus: (() => void) | undefined
const bilibiliConnected = computed(() => platforms.value.some(item => item.platform_id === 'bilibili' && ['connecting', 'connected', 'disconnecting'].includes(item.status)))
const kuaishouConnected = computed(() => platforms.value.some(item => item.platform_id === 'kuaishou' && ['connecting', 'connected', 'disconnecting'].includes(item.status)))
const huyaConnected = computed(() => platforms.value.some(item => item.platform_id === 'huya' && ['connecting', 'connected', 'disconnecting'].includes(item.status)))

async function submitBrowserCookie() {
  const ok = await loginBilibiliWithCookie(browserCookie.value)
  if (ok) browserCookie.value = ''
}
async function saveRoomID() {
  if (await saveBilibiliRoomID(roomID.value)) {
    await loadBilibiliSettings()
    await refreshPlatforms()
  }
}
async function saveKuaishouRoomID() {
  if (await saveKuaishouRoomIDValue(kuaishouRoomID.value)) {
    await loadKuaishouSettings()
    kuaishouRoomID.value = kuaishouSettings.value.room_id
    await refreshPlatforms()
  }
}
async function saveHuyaRoomID() {
  if (await saveHuyaRoomIDValue(huyaRoomID.value)) {
    await loadHuyaSettings()
    huyaRoomID.value = huyaSettings.value.room_id
    await refreshPlatforms()
  }
}

async function setAutoCaptureEnabled(enabled: boolean) {
  try {
    await setKuaishouAutoCaptureEnabled(enabled)
    if (autoCaptureResultTimer) clearInterval(autoCaptureResultTimer)
    autoCaptureResultTimer = undefined
    if (enabled) {
      void refreshKuaishouAutoCaptureStreamInfo()
      autoCaptureResultTimer = setInterval(() => { void refreshKuaishouAutoCaptureStreamInfo() }, 1000)
    }
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : String(error))
  }
}

async function copyStreamValue(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success('已复制')
  } catch {
    ElMessage.error('复制失败，请检查剪贴板权限')
  }
}
async function runAction(platformID: string, action: 'connect' | 'disconnect') {
  busyPlatformID.value = platformID
  try {
    if (action === 'connect') await connectPlatform(platformID)
    else await disconnectPlatform(platformID)
  } finally {
    busyPlatformID.value = ''
    void refreshPlatforms()
  }
}
onMounted(() => {
  void refreshPlatforms()
  void refreshBilibiliAccount()
  void refreshKuaishouAccount()
  void refreshHuyaAccount()
  void loadHuyaSettings().then(() => { huyaRoomID.value = huyaSettings.value.room_id })
  void loadKuaishouSettings().then(() => { kuaishouRoomID.value = kuaishouSettings.value.room_id })
  void loadBilibiliSettings().then(() => { roomID.value = bilibiliSettings.value.room_id })
  pollTimer = setInterval(() => { if (bilibiliLoginSession.value) void pollBilibiliLogin(); if (kuaishouLoginSession.value) void pollKuaishouLogin(); if (huyaLoginSession.value) void pollHuyaLogin() }, 2000)
  unsubscribePlatformStatus = Events.On('platform:status', event => { platforms.value = event.data as typeof platforms.value })
  void refreshKuaishouAutoCaptureEnabled().then(enabled => {
    if (!enabled || autoCaptureResultTimer) return
    void refreshKuaishouAutoCaptureStreamInfo()
    autoCaptureResultTimer = setInterval(() => { void refreshKuaishouAutoCaptureStreamInfo() }, 1000)
  })
})
onUnmounted(() => {
  if (pollTimer) clearInterval(pollTimer)
  if (autoCaptureResultTimer) clearInterval(autoCaptureResultTimer)
  unsubscribePlatformStatus?.()
})
</script>

<template>
  <section class="platform-page">
    <div class="page-heading"><div><p class="eyebrow">LIVE PLATFORM ACCESS</p><h2>平台连接</h2><p class="muted">先完成平台账号授权，再连接直播间。</p></div><el-button :icon="Refresh" @click="refreshPlatforms">刷新状态</el-button></div>
    <el-alert v-if="platformsError" :title="'平台状态读取失败：' + platformsError" type="error" :closable="false" show-icon />
    <el-alert v-if="platformActionError" :title="'连接操作失败：' + platformActionError" type="error" :closable="false" show-icon />
    <el-alert v-if="bilibiliAuthError" :title="'B站登录操作失败：' + bilibiliAuthError" type="error" :closable="false" show-icon />
    <el-alert v-if="bilibiliSettingsError" :title="'B站设置保存失败：' + bilibiliSettingsError" type="error" :closable="false" show-icon />
    <el-alert v-if="kuaishouAuthError" :title="'快手登录操作失败：' + kuaishouAuthError" type="error" :closable="false" show-icon />
    <el-alert v-if="kuaishouSettingsError" :title="'快手设置保存失败：' + kuaishouSettingsError" type="error" :closable="false" show-icon />
    <el-card shadow="never">
      <template #header><div class="card-heading"><div class="card-title"><svg class="bilibili-logo" viewBox="0 0 48 48" role="img" aria-label="哔哩哔哩"><path d="M17 10 12 4M31 10l5-6" /><path d="M11 13h26a4 4 0 0 1 4 4v17a5 5 0 0 1-5 5H12a5 5 0 0 1-5-5V17a4 4 0 0 1 4-4Z" /><path d="M18 22v7m12-7v7" /></svg><span>B 站账号</span></div><el-tag v-if="bilibiliAccount?.is_login" type="success">已登录</el-tag><el-tag v-else type="info">未登录</el-tag></div></template>
      <div v-if="bilibiliAccount?.is_login" class="account-row"><img v-if="avatarSrc && !avatarLoadFailed" class="account-avatar" :src="avatarSrc" alt="B站用户头像" referrerpolicy="no-referrer" @error="avatarLoadFailed = true" /><div v-else class="account-avatar account-avatar-fallback" aria-label="头像暂不可用">B</div><div class="account-info"><strong>{{ bilibiliAccount.name }}</strong><span>UID：{{ bilibiliAccount.uid }}</span></div><el-button type="danger" plain :loading="bilibiliAuthBusy" :disabled="bilibiliConnected" @click="logoutBilibili">退出登录</el-button></div>
      <div v-else class="login-area">
        <div v-if="bilibiliLoginSession" class="qr-panel"><img :src="bilibiliLoginSession.qr_code_data_url" alt="B站登录二维码" /><div><strong>{{ bilibiliLoginStatus?.message || '请使用哔哩哔哩手机客户端扫码' }}</strong><p>二维码有效期约 3 分钟，过期后请重新生成。</p><el-button v-if="bilibiliLoginStatus?.status === 'expired'" type="primary" @click="startBilibiliLogin">重新生成二维码</el-button></div></div>
        <div v-else class="login-prompt"><p>连接 B 站直播间前，需要先完成账号登录。</p><el-button type="primary" :loading="bilibiliAuthBusy" @click="startBilibiliLogin">扫码登录 B 站</el-button></div>
        <el-divider>或使用浏览器 Cookie 登录</el-divider>
        <div class="cookie-login"><el-input v-model="browserCookie" type="password" show-password autocomplete="off" placeholder="粘贴浏览器中 bilibili.com 的 Cookie 请求头（包含 SESSDATA）" /><div class="cookie-actions"><span>仅提取登录验证所需字段；验证成功后使用 Windows DPAPI 加密保存。</span><el-button type="primary" :loading="bilibiliCookieBusy" :disabled="!browserCookie.trim()" @click="submitBrowserCookie">使用 Cookie 登录</el-button></div></div>
      </div>
      <el-divider />
      <div class="room-settings"><div><div class="room-label-row"><strong>直播间房间号</strong><span v-if="bilibiliConnected" class="hint">直播间连接中或已连接时，不能修改房间号或退出账号。</span></div><p>填写直播间 URL 中的房间号，设置保存在本地配置。</p></div><div class="room-controls"><el-input-number v-model="roomID" :min="1" :max="2147483647" :disabled="bilibiliConnected" controls-position="right" /><el-button type="primary" :loading="bilibiliSettingsBusy" :disabled="bilibiliConnected || roomID === bilibiliSettings.room_id" @click="saveRoomID">保存房间号</el-button></div></div>
    </el-card>
    <el-card shadow="never" class="kuaishou-account-card">
      <template #header><div class="card-heading"><div class="card-title"><span class="kuaishou-logo" aria-hidden="true">快</span><span>快手账号</span></div><el-tag v-if="kuaishouAccount?.is_login" type="success">已登录</el-tag><el-tag v-else type="info">未登录</el-tag></div></template>
      <div v-if="kuaishouAccount?.is_login" class="account-row"><img v-if="kuaishouAvatarSrc && !kuaishouAvatarLoadFailed" class="account-avatar" :src="kuaishouAvatarSrc" alt="快手用户头像" referrerpolicy="no-referrer" @error="kuaishouAvatarLoadFailed = true" /><div v-else class="account-avatar account-avatar-fallback kuaishou-avatar">快</div><div class="account-info"><strong>{{ kuaishouAccount.name || '快手用户' }}</strong><span>用户 ID：{{ kuaishouAccount.uid }}</span></div><el-button type="danger" plain :loading="kuaishouAuthBusy" :disabled="kuaishouConnected" @click="logoutKuaishou">退出登录</el-button></div>
      <div v-else class="login-area">
        <div v-if="kuaishouLoginSession" class="qr-panel"><img :src="kuaishouLoginSession.qr_code_data_url" alt="快手登录二维码" /><div><strong>{{ kuaishouLoginStatus?.message || '请使用快手手机客户端扫码' }}</strong><p>请在快手 APP 中扫码并确认登录；二维码过期后可重新生成。</p><el-button v-if="kuaishouLoginStatus?.status === 'expired'" type="primary" @click="startKuaishouLogin">重新生成二维码</el-button></div></div>
        <div v-else class="login-prompt"><p>使用快手 APP 扫码登录，登录凭据将通过 Windows DPAPI 加密保存在本机。</p><el-button type="primary" :loading="kuaishouAuthBusy" @click="startKuaishouLogin">扫码登录快手</el-button></div>
      </div>
      <el-divider />
      <div class="room-settings"><div><div class="room-label-row"><strong>直播间房间号</strong><span v-if="kuaishouConnected" class="hint">连接中或已连接时，不能修改直播间。</span></div><p>填写要连接的主播直播间号，或粘贴该直播间链接。扫码登录获取的账号 UID 已单独显示，无需重复填写。</p></div><div class="room-controls"><el-input v-model="kuaishouRoomID" clearable placeholder="直播间号或快手直播间链接" :disabled="kuaishouConnected" style="width: 260px" /><el-button type="primary" :loading="kuaishouSettingsBusy" :disabled="kuaishouConnected || kuaishouRoomID.trim() === kuaishouSettings.room_id" @click="saveKuaishouRoomID">保存</el-button></div></div>
      <el-divider />
      <div class="stream-capture">
        <div class="stream-capture-heading">
          <div><strong>第三方直播流（RTMP）</strong><p>手动获取会立即扫描；自动获取设置会在重启后保留；快手连接成功后，每秒读取系统内部直播状态，检测到开播后启动捕获，并持续监控推流地址变化。</p></div>
          <div class="stream-capture-actions"><el-switch :model-value="kuaishouAutoCaptureEnabled" active-text="自动获取推流码" @change="setAutoCaptureEnabled" /><el-button type="primary" :loading="kuaishouStreamCaptureBusy" :disabled="kuaishouStreamCaptureBusy" @click="captureKuaishouStreamInfo">手动获取</el-button></div>
        </div>
        <el-alert v-if="kuaishouStreamCaptureError" :title="kuaishouStreamCaptureError" type="error" :closable="false" show-icon />
        <template v-if="kuaishouStreamInfo">
          <div class="stream-result-row"><strong>推流服务器</strong><el-input :model-value="kuaishouStreamInfo.server" readonly /><el-button @click="copyStreamValue(kuaishouStreamInfo.server)">复制</el-button></div>
          <div class="stream-result-row"><strong>推流密钥</strong><el-input :model-value="kuaishouStreamInfo.key" type="password" show-password readonly /><el-button @click="copyStreamValue(kuaishouStreamInfo.key)">复制</el-button></div>
          <p class="stream-source">捕获来源：{{ kuaishouStreamInfo.process }}。推流密钥属于敏感信息，仅保存在当前界面内存中，不写入配置文件或日志。</p>
        </template>
      </div>
    </el-card>
    <el-card shadow="never" class="huya-account-card">
      <template #header><div class="card-heading"><div class="card-title"><svg class="huya-logo" viewBox="0 0 48 48" role="img" aria-label="虎牙直播"><path class="huya-mark" d="M7.5 18.5 11 8.8q1-2.8 4-1.6l8.8 4.1q2.2-1 4.4 0L37 7.2q3-1.2 4 1.6l3.5 9.7q2 5.2-.4 12.2C41 40 33.2 45 24 45S7 40 4.9 30.7q-2.4-7 .6-12.2Z"/><path class="huya-face" d="M10.5 23.5c1.4-7.1 7-11.2 13.5-11.2s12.1 4.1 13.5 11.2c1.1 5.8-3.1 11.1-13.5 11.1S9.4 29.3 10.5 23.5Z"/><path class="huya-play" d="M21 19.1q-2.2-1.3-2.2 1.3v8.2q0 2.6 2.2 1.3l8-4.1q2.3-1.2 0-2.5Z"/><path class="huya-stripe" d="m8 31 7-4-3 9m28-5-7-4 3 9M18 39l3-4m9 4-3-4"/></svg><span>虎牙账号</span></div><el-tag v-if="huyaAccount?.is_login" type="success">已登录</el-tag><el-tag v-else type="info">未登录</el-tag></div></template>
      <el-alert v-if="huyaAuthError" :title="'虎牙登录操作失败：' + huyaAuthError" type="error" :closable="false" show-icon />
      <el-alert v-if="huyaSettingsError" :title="'虎牙设置保存失败：' + huyaSettingsError" type="error" :closable="false" show-icon />
      <div v-if="huyaAccount?.is_login" class="account-row">
        <svg class="huya-logo huya-avatar" viewBox="0 0 48 48" role="img" aria-label="虎牙直播"><path class="huya-mark" d="M7.5 18.5 11 8.8q1-2.8 4-1.6l8.8 4.1q2.2-1 4.4 0L37 7.2q3-1.2 4 1.6l3.5 9.7q2 5.2-.4 12.2C41 40 33.2 45 24 45S7 40 4.9 30.7q-2.4-7 .6-12.2Z"/><path class="huya-face" d="M10.5 23.5c1.4-7.1 7-11.2 13.5-11.2s12.1 4.1 13.5 11.2c1.1 5.8-3.1 11.1-13.5 11.1S9.4 29.3 10.5 23.5Z"/><path class="huya-play" d="M21 19.1q-2.2-1.3-2.2 1.3v8.2q0 2.6 2.2 1.3l8-4.1q2.3-1.2 0-2.5Z"/><path class="huya-stripe" d="m8 31 7-4-3 9m28-5-7-4 3 9M18 39l3-4m9 4-3-4"/></svg>
        <div class="account-info"><strong>{{ huyaAccount.name || '虎牙用户' }}</strong><span>用户 ID：{{ huyaAccount.uid }}</span></div>
        <el-button type="danger" plain :loading="huyaAuthBusy" :disabled="huyaConnected" @click="logoutHuya">退出登录</el-button>
      </div>
      <div v-else class="login-area">
        <div v-if="huyaLoginSession" class="qr-panel"><img :src="huyaLoginSession.qr_code_data_url" alt="虎牙登录二维码" /><div><strong>{{ huyaLoginStatus?.message || '请使用虎牙直播 APP 扫码' }}</strong><p>请在虎牙 APP 中扫码并确认登录；二维码过期后可重新生成。</p><el-button v-if="huyaLoginStatus?.status === 'expired'" type="primary" @click="startHuyaLogin">重新生成二维码</el-button></div></div>
        <div v-else class="login-prompt"><p>连接虎牙直播间前，需要先使用虎牙 APP 扫码登录。</p><el-button type="primary" :loading="huyaAuthBusy" @click="startHuyaLogin">扫码登录虎牙</el-button></div>
      </div>
      <el-divider />
      <div class="room-settings"><div><div class="room-label-row"><strong>直播间房间号</strong><span v-if="huyaConnected" class="hint">连接中或已连接时，不能修改直播间。</span></div><p>登录账号与直播间分开管理。填写要连接的虎牙直播间号或直播间链接，保存后再通过下方连接操作启动事件接收。</p></div><div class="room-controls"><el-input v-model="huyaRoomID" clearable :disabled="huyaConnected" placeholder="虎牙房间号或 https://www.huya.com/房间号" style="width: 320px" /><el-button type="primary" :loading="huyaSettingsBusy" :disabled="huyaConnected || huyaRoomID.trim() === huyaSettings.room_id" @click="saveHuyaRoomID">保存</el-button></div></div>
    </el-card>
    <el-card shadow="never" class="planned-platform-card">
      <template #header><div class="card-heading"><div class="card-title"><svg class="douyin-logo" viewBox="0 0 48 48" role="img" aria-label="抖音"><path class="douyin-cyan" d="M29 7v22.5a8 8 0 1 1-7-7.95V14.5c4.2 4.2 8.5 6.3 13 6.5V13c-2.7-.5-4.8-2.5-6-6Z" /><path class="douyin-red" d="M32 7v22.5a8 8 0 1 1-7-7.95V14.5c4.2 4.2 8.5 6.3 13 6.5V13c-2.7-.5-4.8-2.5-6-6Z" /><path class="douyin-main" d="M30.5 7v22.5a8 8 0 1 1-7-7.95V14.5c4.2 4.2 8.5 6.3 13 6.5V13c-2.7-.5-4.8-2.5-6-6Z" /></svg><span>抖音账号</span></div><el-tag type="info" effect="plain">暂未接入</el-tag></div></template>
      <div class="planned-platform-content"><span>抖音直播平台</span><p>已预留平台入口，登录、直播间连接及弹幕功能将在后续版本开发。</p></div>
    </el-card>
    <el-card shadow="never">
      <template #header><div class="card-heading"><span>直播间连接状态</span><el-tag size="small" effect="plain">{{ platforms.length }} 个适配器</el-tag></div></template>
      <el-empty v-if="platforms.length === 0" description="尚未接入直播平台适配器" :image-size="100"><template #default><p class="empty-note">平台连接管理服务已就绪。</p></template></el-empty>
      <el-table v-else :data="platforms" row-key="platform_id">
        <el-table-column label="直播平台" min-width="110"><template #default="{ row }">{{ row.display_name || row.platform_id }}</template></el-table-column>
        <el-table-column label="直播间房间号" width="140"><template #default="{ row }">{{ row.room_id || '-' }}</template></el-table-column>
        <el-table-column label="连接状态" width="150"><template #default="{ row }"><el-tag :type="statusTypes[row.status] ?? 'info'" effect="light">{{ statusLabels[row.status] ?? row.status }}</el-tag></template></el-table-column>
        <el-table-column label="直播状态" width="150"><template #default="{ row }"><el-tag :type="liveStatusTypes[row.live_status] ?? 'info'" effect="light">{{ liveStatusLabels[row.live_status] ?? '等待状态同步' }}</el-tag></template></el-table-column>
        <el-table-column prop="error" label="错误信息" min-width="220" show-overflow-tooltip />
        <el-table-column label="操作" width="250" fixed="right"><template #default="{ row }"><el-button v-if="row.status === 'disconnected' || row.status === 'failed'" type="primary" plain size="small" :loading="busyPlatformID === row.platform_id" :disabled="!!busyPlatformID || (row.platform_id === 'huya' && (!huyaAccount?.is_login || !huyaSettings.room_id))" @click="runAction(row.platform_id, 'connect')">连接</el-button><el-button v-else-if="row.status === 'connected'" type="danger" plain size="small" :loading="busyPlatformID === row.platform_id" :disabled="!!busyPlatformID" @click="runAction(row.platform_id, 'disconnect')">断开连接</el-button><el-button v-else size="small" disabled>处理中</el-button></template></el-table-column>
      </el-table>
    </el-card>

  </section>
</template>

<style scoped>
.platform-page{display:flex;flex-direction:column;gap:20px}.page-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:20px}.eyebrow{margin:0 0 9px;color:var(--el-color-primary);font-size:11px;letter-spacing:.16em}h2{margin:0;font-size:25px;font-weight:650}.muted{margin:9px 0 0;color:var(--el-text-color-secondary)}.card-heading{display:flex;align-items:center;justify-content:space-between;font-weight:600}.card-title{display:flex;align-items:center;gap:10px}.bilibili-logo{width:28px;height:28px;fill:none;stroke:#00A1D6;stroke-width:3;stroke-linecap:round;stroke-linejoin:round;flex:none}.huya-logo{display:inline-flex;width:28px;height:28px;flex:none;overflow:visible}.huya-mark{fill:#ffa900}.huya-face{fill:#fff}.huya-play{fill:#bc5023}.huya-stripe{fill:none;stroke:#bc5023;stroke-width:2.2;stroke-linecap:round;stroke-linejoin:round}.huya-avatar{width:52px;height:52px;padding:5px;border:1px solid var(--el-border-color);border-radius:50%;background:#fff;box-sizing:border-box}.kuaishou-logo{display:inline-flex;width:28px;height:28px;align-items:center;justify-content:center;border-radius:8px;background:#ff4d4f;color:#fff;font-size:15px;font-weight:800;flex:none}.kuaishou-avatar{background:#ff4d4f;color:#fff}.douyin-logo{width:28px;height:28px;flex:none;fill:none;stroke-width:3.2;stroke-linecap:round;stroke-linejoin:round}.douyin-cyan{stroke:#25F4EE;transform:translate(-1.2px,0)}.douyin-red{stroke:#FE2C55;transform:translate(1.2px,0)}.douyin-main{stroke:var(--el-text-color-primary)}.planned-platform-content{display:flex;flex-direction:column;gap:6px}.planned-platform-content span{font-weight:600}.planned-platform-content p{margin:0;color:var(--el-text-color-secondary);font-size:13px}.empty-note{color:var(--el-text-color-secondary);font-size:13px}.account-row{display:flex;align-items:center;gap:16px}.account-avatar{width:52px;height:52px;flex:none;border-radius:50%;object-fit:cover;background:var(--el-fill-color);border:1px solid var(--el-border-color)}.account-avatar-fallback{display:flex;align-items:center;justify-content:center;color:var(--el-text-color-secondary);font-size:20px;font-weight:700}.account-info{display:flex;flex:1;flex-direction:column;gap:6px}.account-info span,.login-prompt p,.qr-panel p,.room-settings p,.hint{color:var(--el-text-color-secondary);font-size:13px}.login-prompt{display:flex;align-items:center;justify-content:space-between;gap:20px}.qr-panel{display:flex;align-items:center;gap:24px}.qr-panel img{width:180px;height:180px}.qr-panel p{margin:8px 0 0}.cookie-login{display:flex;flex-direction:column;gap:10px}.cookie-actions{display:flex;align-items:center;justify-content:space-between;gap:16px}.cookie-actions span{color:var(--el-text-color-secondary);font-size:12px}.room-heading{margin-bottom:16px}.room-settings{display:flex;align-items:center;justify-content:space-between;gap:20px}.room-settings p{margin:7px 0 0}.room-label-row{display:flex;align-items:center;gap:14px;flex-wrap:wrap}.room-controls{display:flex;align-items:center;gap:12px}.stream-capture{display:flex;flex-direction:column;gap:12px}.stream-capture-heading{display:flex;align-items:center;justify-content:space-between;gap:20px}.stream-capture-actions{display:flex;align-items:center;gap:16px;flex:none}.stream-capture-heading p,.stream-source{margin:7px 0 0;color:var(--el-text-color-secondary);font-size:12px}.stream-result-row{display:grid;grid-template-columns:100px minmax(0,1fr) auto;align-items:center;gap:10px}.stream-source{margin-top:0}.hint{margin:0;color:var(--el-text-color-secondary);font-size:12px}
</style>
