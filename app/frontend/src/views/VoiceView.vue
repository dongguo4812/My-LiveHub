<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Loading } from '@element-plus/icons-vue'
import { Events } from '@wailsio/runtime'
import * as VoiceService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/voice/voiceservice.js'
import { disableVoiceAudioAndForget, enableVoiceAudioAndRemember, voiceAudioPlaying, voiceAudioUnlocked, unlockVoiceAudio } from '../services/voiceAudio'

type VoiceConfig = Awaited<ReturnType<typeof VoiceService.GetConfig>>
type VoiceStatus = Awaited<ReturnType<typeof VoiceService.GetStatus>>
type VoiceOption = Awaited<ReturnType<typeof VoiceService.GetVoices>>[number]

const config = ref<VoiceConfig | null>(null)
const status = ref<VoiceStatus | null>(null)
const voices = ref<VoiceOption[]>([])
const loading = ref(false)
const saving = ref(false)
const voiceLoading = ref(false)
const error = ref('')
const success = ref('')
const testText = ref('My-LiveHub 语音播报测试。')
const engineOptions = [
  { label: 'Microsoft Edge TTS', value: 'edge' },
  { label: '火山引擎 TTS', value: 'volcengine' },
] as const
const engineLabel = computed(() => engineOptions.find(item => item.value === config.value?.engine)?.label ?? '未知引擎')
let unsubscribeStatus: (() => void) | undefined
let voiceLoadSequence = 0

const edgeChineseVoiceNames: Record<string, string> = {
  "zh-CN-XiaoxiaoNeural": "晓晓 · 普通话女声",
  "zh-CN-XiaoyiNeural": "晓伊 · 普通话女声",
  "zh-CN-YunjianNeural": "云健 · 普通话男声",
  "zh-CN-YunxiNeural": "云希 · 普通话男声",
  "zh-CN-YunxiaNeural": "云夏 · 普通话男童声",
  "zh-CN-YunyangNeural": "云扬 · 普通话男声",
  "zh-CN-liaoning-XiaobeiNeural": "晓北 · 东北女声",
  "zh-CN-shaanxi-XiaoniNeural": "晓妮 · 陕西女声",
  "zh-HK-HiuGaaiNeural": "晓佳 · 粤语女声",
  "zh-HK-HiuMaanNeural": "晓曼 · 粤语女声",
  "zh-HK-WanLungNeural": "云龙 · 粤语男声",
  "zh-TW-HsiaoChenNeural": "晓臻 · 台湾女声",
  "zh-TW-HsiaoYuNeural": "晓雨 · 台湾女声",
  "zh-TW-YunJheNeural": "云哲 · 台湾男声",
}

function voiceDisplayName(item: VoiceOption) {
  return edgeChineseVoiceNames[item.id] ?? `${item.name} · ${item.locale} · ${item.gender}`
}

const rate = computed({
  get: () => Number.parseInt(config.value?.rate ?? '+0%', 10) || 0,
  set: (value: number) => { if (config.value) config.value.rate = `${value >= 0 ? '+' : ''}${value}%` },
})
const volume = computed({
  get: () => Number.parseInt(config.value?.volume ?? '+0%', 10) || 0,
  set: (value: number) => { if (config.value) config.value.volume = `${value >= 0 ? '+' : ''}${value}%` },
})
const pitch = computed({
  get: () => Number.parseInt(config.value?.pitch ?? '+0Hz', 10) || 0,
  set: (value: number) => { if (config.value) config.value.pitch = `${value >= 0 ? '+' : ''}${value}Hz` },
})

async function loadConfig() {
  loading.value = true
  error.value = ''
  try {
    config.value = await VoiceService.GetConfig()
    await loadVoices()
    status.value = await VoiceService.GetStatus()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    loading.value = false
  }
}

async function loadVoices() {
  const currentConfig = config.value
  if (!currentConfig) return
  const sequence = ++voiceLoadSequence
  const engine = currentConfig.engine
  voiceLoading.value = true
  try {
    let result = await VoiceService.GetVoicesForEngine(engine, engine === 'edge' ? 'zh' : 'zh-CN')
    if (!result.some(item => item.id === currentConfig.voice)) {
      result = await VoiceService.GetVoicesForEngine(engine, '')
    }
    if (sequence !== voiceLoadSequence || config.value?.engine !== engine) return
    voices.value = result
    if (!result.some(item => item.id === currentConfig.voice)) {
      currentConfig.voice = result[0]?.id ?? ''
    }
  } catch (reason) {
    if (sequence === voiceLoadSequence) {
      error.value = reason instanceof Error ? reason.message : String(reason)
    }
  } finally {
    if (sequence === voiceLoadSequence) voiceLoading.value = false
  }
}

async function handleEngineChange() {
  if (!config.value) return
  config.value.voice = ''
  await loadVoices()
}

async function saveConfig() {
  if (!config.value) return
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    await VoiceService.SaveConfig(config.value)
    success.value = '语音设置已保存'
    status.value = await VoiceService.GetStatus()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  } finally {
    saving.value = false
  }
}

async function enableAudioOutput() {
  error.value = ''
  success.value = ''
  try {
    const enabled = await enableVoiceAudioAndRemember()
    if (!enabled) {
      error.value = '浏览器尚未允许音频输出，请再次点击启用音频输出'
      return
    }
    if (config.value) config.value.audio_output_enabled = true
    success.value = '音频输出已启用，设置将在重启后自动尝试恢复'
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  }
}

async function disableAudioOutput() {
  error.value = ''
  success.value = ''
  try {
    const disabled = await disableVoiceAudioAndForget()
    if (!disabled) {
      error.value = '音频上下文仍在运行，停用状态未能确认'
      return
    }
    if (config.value) config.value.audio_output_enabled = false
    success.value = '音频输出已停用，当前播报已停止并清空队列'
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  }
}

async function testSpeech() {
  error.value = ''
  success.value = ''
  try {
    if (!voiceAudioUnlocked.value) {
      const unlocked = await unlockVoiceAudio()
      if (!unlocked) {
        error.value = '无法启用音频输出，请检查系统音频设备'
        return
      }
    }
    await VoiceService.TestSpeech(testText.value)
    success.value = '测试语音已加入播报队列'
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : String(reason)
  }
}

async function pauseSpeech() {
  await VoiceService.PauseSpeech()
}
async function resumeSpeech() {
  await VoiceService.ResumeSpeech()
}
async function stopSpeech() {
  await VoiceService.StopSpeech()
  status.value = await VoiceService.GetStatus()
}

onMounted(() => {
  void loadConfig()
  unsubscribeStatus = Events.On('voice:status', event => {
    status.value = event.data as VoiceStatus
  })
})
onUnmounted(() => {
  unsubscribeStatus?.()
})
</script>

<template>
  <section class="voice-page">
    <header class="page-heading">
      <div>
        <p class="eyebrow">VOICE OUTPUT</p>
        <h2>语音播报</h2>
        <p class="description">通过统一语音引擎接口处理平台事件，支持 Edge TTS 和火山引擎 TTS。</p>
      </div>
      <el-tag :type="status?.running ? 'success' : 'info'" effect="plain">
        {{ status?.running ? '模块运行中' : '模块未启动' }}
      </el-tag>
    </header>

    <el-alert v-if="error" :title="error" type="error" :closable="true" show-icon @close="error = ''" />
    <el-alert v-if="success" :title="success" type="success" :closable="true" show-icon @close="success = ''" />

    <el-card shadow="never">
      <template #header><div class="card-heading"><strong>播报引擎</strong><el-tag type="success">{{ engineLabel }}</el-tag></div></template>
      <div v-if="loading && !config" class="loading-state" role="status" aria-live="polite">
        <el-icon class="is-loading"><Loading /></el-icon>
        <span>正在加载语音设置…</span>
      </div>
      <div v-else-if="config" class="setting-list">
        <div class="setting-row">
          <div><strong>启用语音播报</strong><p>启用后，事件中心的新事件会进入语音播报队列。</p></div>
          <el-switch v-model="config.enabled" />
        </div>
        <el-divider />
        <div class="setting-row">
          <div><strong>语音引擎</strong><p>选择 Edge 或火山引擎；切换后会重新加载对应音色。</p></div>
          <el-select v-model="config.engine" style="width: 320px" @change="handleEngineChange">
            <el-option v-for="item in engineOptions" :key="item.value" :label="item.label" :value="item.value" />
          </el-select>
        </div>
        <el-divider />
        <div class="setting-row">
          <div><strong>播报声音</strong><p>从当前引擎的在线音色目录加载可用声音。</p></div>
          <el-select v-model="config.voice" filterable :loading="voiceLoading" placeholder="选择语音" style="width: 360px">
            <el-option v-for="item in voices" :key="item.id" :label="voiceDisplayName(item)" :value="item.id" />
          </el-select>
        </div>
        <el-divider />
        <div class="slider-row"><div><strong>语速</strong><span>{{ config.rate }}</span></div><el-slider v-model="rate" :min="-50" :max="50" :disabled="config.engine === 'volcengine'" /></div>
        <div class="slider-row"><div><strong>音量</strong><span>{{ config.volume }}</span></div><el-slider v-model="volume" :min="-50" :max="50" :disabled="config.engine !== 'edge'" /></div>
        <div class="slider-row"><div><strong>音调</strong><span>{{ config.pitch }}</span></div><el-slider v-model="pitch" :min="-50" :max="50" :disabled="config.engine === 'volcengine'" /></div>
        <p v-if="config.engine === 'volcengine'" class="hint">当前火山引擎 API 暂不支持通过此接口调整语速、音量和音调。</p>
      </div>
      <div class="card-actions">
        <el-button type="primary" :loading="saving" @click="saveConfig">保存设置</el-button>
        <el-button @click="loadConfig">重新加载</el-button>
      </div>
    </el-card>

    <el-card shadow="never">
      <template #header><strong>事件播报范围</strong></template>
      <div v-if="config" class="event-grid">
        <el-checkbox v-model="config.events.danmaku">弹幕</el-checkbox>
        <el-checkbox v-model="config.events.gift">礼物</el-checkbox>
        <el-checkbox v-model="config.events.super_chat">醒目留言（SC）</el-checkbox>
        <el-checkbox v-model="config.events.guard">舰队上舰</el-checkbox>
        <el-checkbox v-model="config.events.follow">关注</el-checkbox>
        <el-checkbox v-model="config.events.welcome">进场</el-checkbox>
        <el-checkbox v-model="config.events.share">分享</el-checkbox>
        <el-checkbox v-model="config.events.like">点赞</el-checkbox>
      </div>
      <p class="hint">默认关闭进场和点赞播报，避免高频事件造成语音队列拥堵。修改后请保存设置。</p>
    </el-card>

    <el-card shadow="never">
      <template #header>
        <div class="card-heading">
          <strong>播报控制与测试</strong>
          <el-tag :type="voiceAudioUnlocked ? 'success' : 'info'" effect="plain">
            {{ voiceAudioUnlocked ? '音频已启用' : '音频已停用' }}
          </el-tag>
        </div>
      </template>
      <div class="audio-unlock">
        <div><strong>音频输出</strong><p>启用偏好会保存，重启后自动尝试恢复。</p></div>
        <el-button
          type="primary"
          :disabled="!config"
          @click="voiceAudioUnlocked || config?.audio_output_enabled ? disableAudioOutput() : enableAudioOutput()"
        >
          {{ voiceAudioUnlocked || config?.audio_output_enabled ? '停用音频输出' : '启用音频输出' }}
        </el-button>
      </div>
      <el-alert v-if="config?.audio_output_enabled && !voiceAudioUnlocked" title="已记住启用偏好，但当前 WebView 尚未获得音频播放权限；请点击按钮恢复。" type="warning" :closable="false" show-icon />
      <el-divider />
      <el-input v-model="testText" maxlength="500" show-word-limit placeholder="输入测试播报内容" @keyup.enter="testSpeech" />
      <div class="card-actions">
        <el-button type="primary" :disabled="!voiceAudioUnlocked" @click="testSpeech">测试播报</el-button>
        <el-button :disabled="!status?.speaking && !voiceAudioPlaying" @click="pauseSpeech">暂停</el-button>
        <el-button @click="resumeSpeech">继续</el-button>
        <el-button type="danger" plain @click="stopSpeech">停止并清空队列</el-button>
      </div>
      <div class="status-grid">
        <div><small>当前状态</small><strong>{{ voiceAudioPlaying ? '正在播放' : status?.speaking ? '正在合成' : '空闲' }}</strong></div>
        <div><small>待播数量</small><strong>{{ status?.queued ?? 0 }}</strong></div>
        <div><small>丢弃数量</small><strong>{{ status?.dropped ?? 0 }}</strong></div>
      </div>
      <p v-if="status?.current_text" class="current-text">当前内容：{{ status.current_text }}</p>
      <el-alert v-if="status?.last_error" :title="status.last_error" type="warning" :closable="false" show-icon />
    </el-card>
  </section>
</template>

<style scoped>
.voice-page{display:flex;flex-direction:column;gap:20px}.loading-state{display:flex;align-items:center;justify-content:center;gap:10px;min-height:88px;color:var(--el-text-color-secondary);font-size:13px}.page-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:20px}.page-heading h2{margin:0;font-size:25px}.eyebrow{margin:0 0 9px;color:var(--app-accent);font-size:11px;letter-spacing:.15em}.description,.setting-row p,.hint,.audio-unlock p{color:var(--el-text-color-secondary);font-size:13px}.card-heading{display:flex;align-items:center;justify-content:space-between}.setting-list{display:flex;flex-direction:column;gap:8px}.setting-row,.audio-unlock{display:flex;align-items:center;justify-content:space-between;gap:24px}.setting-row p,.audio-unlock p{margin:6px 0 0}.slider-row{display:grid;grid-template-columns:140px 1fr;align-items:center;gap:24px;margin:16px 0}.slider-row div{display:flex;justify-content:space-between;gap:12px}.slider-row span{color:var(--el-text-color-secondary);font-variant-numeric:tabular-nums}.card-actions{display:flex;justify-content:flex-end;gap:10px;margin-top:20px}.event-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:16px}.hint{margin:16px 0 0}.status-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px;margin-top:18px}.status-grid div{display:flex;flex-direction:column;gap:6px;padding:14px;border:1px solid var(--app-border);border-radius:9px;background:var(--app-bg-control)}.status-grid small{color:var(--el-text-color-secondary)}.status-grid strong{font-size:20px}.current-text{color:var(--el-text-color-secondary);font-size:13px;overflow-wrap:anywhere}@media(max-width:900px){.event-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.setting-row,.audio-unlock{align-items:flex-start;flex-direction:column}.slider-row{grid-template-columns:1fr;gap:4px}}
</style>
