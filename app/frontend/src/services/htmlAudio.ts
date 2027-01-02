import { Events } from '@wailsio/runtime'
import * as MusicService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/musicservice.js'

function logPollingError(...values: unknown[]) {
  if (window.myLiveHubLog) window.myLiveHubLog.polling('music', 'ERROR', ...values)
  else console.error(...values)
}

function logPlaybackTrace(...values: unknown[]) {
  if (window.myLiveHubLog) window.myLiveHubLog.polling('music', 'INFO', ...values)
  else console.info(...values)
}

type Resource = {
  url: string
  source_id: string
  track_id: string
  quality: string
  requires_proxy?: boolean
  headers?: Record<string, string>
}
type Command = {
  command: 'load' | 'play' | 'pause' | 'stop' | 'seek' | 'volume' | 'loudness-normalization'
  session_id: number
  track: unknown
  resource: Resource
  position_ms?: number
  autoplay?: boolean
  volume?: number
  loudness_normalization?: boolean
}

let audio: HTMLAudioElement
let activeSession = 0
let htmlAudioEventSequence = 0
let disposed = false
let audioContext: AudioContext | null = null
let mediaSource: MediaElementAudioSourceNode | null = null
let normalizerNode: AudioWorkletNode | null = null
let outputGain: GainNode | null = null
let userVolume = 1
const lastAudibleVolumeStorageKey = 'mylivehub.music.lastAudibleVolume'

function loadLastAudibleVolume(): number {
  try {
    const value = Number(window.localStorage.getItem(lastAudibleVolumeStorageKey))
    return Number.isFinite(value) && value > 0 && value <= 1 ? value : 1
  } catch {
    return 1
  }
}

let lastAudibleVolume = loadLastAudibleVolume()
let webAudioAttached = false
let mediaElementHasLoadedTrack = false
// If a previous AudioContext cannot be confirmed closed, do not create another
// graph: fall back to native HTMLAudio until that close operation eventually settles.
let audioContextShutdownUncertain = false

const AUDIO_OPERATION_TIMEOUT_MS = 10_000
const AUDIO_CONTEXT_CLOSE_TIMEOUT_MS = 5_000
const AUDIO_WORKLET_DISPOSE_TIMEOUT_MS = 1_000
function withAudioOperationTimeout<T>(operation: Promise<T>, timeoutMs: number, label: string): Promise<T> {
  let timeoutID: number | undefined
  const timeout = new Promise<never>((_, reject) => {
    timeoutID = window.setTimeout(() => reject(new Error(`${label} timed out after ${timeoutMs}ms`)), timeoutMs)
  })
  return Promise.race([operation, timeout]).finally(() => {
    if (timeoutID !== undefined) window.clearTimeout(timeoutID)
  })
}

function rememberAudibleVolume(volume: number) {
  if (volume <= 0) return
  lastAudibleVolume = volume
  try {
    window.localStorage.setItem(lastAudibleVolumeStorageKey, String(volume))
  } catch {
    // Keep the in-memory value when persistent browser storage is unavailable.
  }
}

const htmlAudioMemoryDiagnosticsEnabled = import.meta.env.VITE_MUSIC_MEMORY_DIAGNOSTICS === '1'
const htmlAudioMemoryDiagnosticsNativeNoop = import.meta.env.VITE_MUSIC_MEMORY_DIAGNOSTICS_NATIVE_NOOP === '1'
let htmlAudioDiagTimerTicks = 0
let htmlAudioDiagTicksSkippedInFlight = 0
let htmlAudioDiagReportAttempts = 0
let htmlAudioDiagReportReturnedNull = 0
let htmlAudioDiagNativeMessagesSent = 0
let htmlAudioDiagNativeMessagesFailed = 0
let htmlAudioDiagBindingCallsStarted = 0
let htmlAudioDiagBindingCallsResolved = 0
let htmlAudioDiagBindingCallsRejected = 0
let htmlAudioDiagBindingInFlight = 0
let htmlAudioDiagBindingInFlightPeak = 0
let htmlAudioDiagStartRequested = false
let htmlAudioDiagStartCompleted = false
let htmlAudioDiagStartError = ''
let htmlAudioDiagTimeupdateMode: 'full' | 'binding-only' | 'local' = 'full'
let htmlAudioDiagBindingOnlyCallsStarted = 0
let htmlAudioDiagBindingOnlyCallsResolved = 0
let htmlAudioDiagBindingOnlyCallsRejected = 0
let htmlAudioDiagNoopCallsStarted = 0
let htmlAudioDiagNoopCallsResolved = 0
let htmlAudioDiagNoopCallsRejected = 0
let htmlAudioDiagLocalTicks = 0
let htmlAudioDiagForceHTTPBinding = false

function report(event: string, message = '', source: HTMLAudioElement = audio): Promise<void> | null {
  if (source !== audio || !activeSession) {
    if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') htmlAudioDiagReportReturnedNull++
    return null
  }
  try {
    if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') htmlAudioDiagReportAttempts++
    const positionMS = Number.isFinite(source.currentTime) ? Math.round(source.currentTime * 1000) : 0
    const durationMS = Number.isFinite(source.duration) ? Math.round(source.duration * 1000) : 0

    // In production WebView2, send the 100ms clock directly through its native
    // WebMessage bridge. Wails' HTTP binding path enables Chromium's Network
    // inspector, which retains a native ResourceData record for every request
    // until Network.disable or a main-frame navigation. Diagnostic builds keep
    // the original binding path so the existing IPC instrumentation stays valid.
    const nativeWebView = (window as any).chrome?.webview
    const eventID = event === 'timeupdate' ? '' : `${activeSession}:${++htmlAudioEventSequence}`
    if (event === 'loadstart' || event === 'playing' || event === 'ended' || event === 'error' || event === 'autoplayblocked') {
      logPlaybackTrace('HTMLAudio媒体事件已产生', {
        session_id: activeSession,
        event,
        event_id: eventID,
        current_time: source.currentTime,
        duration: source.duration,
        ready_state: source.readyState,
        network_state: source.networkState,
        message,
      })
    }
    const useNativeTimeupdate = event === 'timeupdate' && !htmlAudioDiagForceHTTPBinding
    const useNativeStateEvent = event !== 'timeupdate' && !htmlAudioMemoryDiagnosticsEnabled
    if ((useNativeTimeupdate || useNativeStateEvent) && typeof nativeWebView?.postMessage === 'function') {
      try {
        const payload = event === 'timeupdate'
          ? (htmlAudioMemoryDiagnosticsNativeNoop
              ? 'mylivehub:html-audio-timeupdate-probe'
              : JSON.stringify({
                  type: 'mylivehub:html-audio-timeupdate',
                  session_id: activeSession,
                  position_ms: positionMS,
                  duration_ms: durationMS,
                }))
          : JSON.stringify({
              type: 'mylivehub:html-audio-event',
              event,
              event_id: eventID,
              session_id: activeSession,
              position_ms: positionMS,
              duration_ms: durationMS,
              message,
            })
        nativeWebView.postMessage(payload)
        if (event === 'ended') logPlaybackTrace('HTMLAudio ended事件postMessage调用已返回', { session_id: activeSession, event_id: eventID })
        if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') htmlAudioDiagNativeMessagesSent++
        return null
      } catch (error) {
        if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') htmlAudioDiagNativeMessagesFailed++
        if (event === 'timeupdate') logPollingError('HTMLAudio native WebMessage bridge failed; falling back to Wails binding', error)
        else console.error('HTMLAudio native WebMessage bridge failed; falling back to Wails binding', error)
      }
    }

    if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') {
      htmlAudioDiagBindingCallsStarted++
      htmlAudioDiagBindingInFlight++
      htmlAudioDiagBindingInFlightPeak = Math.max(htmlAudioDiagBindingInFlightPeak, htmlAudioDiagBindingInFlight)
    }
    const bindingOnly = htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate' && htmlAudioDiagTimeupdateMode === 'binding-only'
    if (bindingOnly) htmlAudioDiagBindingOnlyCallsStarted++
    const request = bindingOnly
      ? MusicService.ReportHTMLAudioEventDiagnosticBindingOnly(activeSession, event, positionMS, durationMS, message)
      : MusicService.ReportHTMLAudioEvent(activeSession, event, positionMS, durationMS, message)
    // The 100ms clock path owns settlement handling in playbackTimeSyncTick.
    // Return the original Wails promise so this path does not build a catch()
    // promise here and then another finally() promise in the polling loop.
    if (event === 'timeupdate') return request
    return request.catch(error => {
      console.error('HTMLAudio state bridge failed', error)
    })
  } catch (error) {
    if (htmlAudioMemoryDiagnosticsEnabled && event === 'timeupdate') {
      htmlAudioDiagReportReturnedNull++
      htmlAudioDiagBindingCallsRejected++
      if (event === 'timeupdate' && htmlAudioDiagTimeupdateMode === 'binding-only') htmlAudioDiagBindingOnlyCallsRejected++
      htmlAudioDiagBindingInFlight--
    }
    if (event === 'timeupdate') logPollingError('HTMLAudio state bridge failed', error)
    else console.error('HTMLAudio state bridge failed', error)
    return null
  }
}

let detachAudioEvents: (() => void) | null = null
let pendingAudioPositionRestore: { element: HTMLAudioElement; position: number } | null = null

function bindAudioEvents(element: HTMLAudioElement): () => void {
  const listeners: Array<[string, EventListener]> = [
    ['loadstart', () => report('loadstart', '', element)],
    ['playing', () => {
      if (element === audio) startPlaybackTimeSyncPolling()
      report('playing', '', element)
    }],
    ['pause', () => {
      if (element === audio) stopPlaybackTimeSyncPolling()
      if (!element.ended) report('pause', '', element)
    }],
    ['durationchange', () => report('durationchange', '', element)],
    ['waiting', () => report('waiting', '', element)],
    ['stalled', () => report('stalled', '', element)],
    ['ended', () => {
      if (element === audio) stopPlaybackTimeSyncPolling()
      logPlaybackTrace('HTMLAudio ended事件触发', { session_id: activeSession, current_time: element.currentTime, duration: element.duration })
      report('ended', '', element)
      if (element !== audio) return
      // Release the completed media player while retaining the reusable
      // Web Audio graph. Suspend it until the next track is loaded.
      element.removeAttribute('src')
      element.load()
      if (webAudioAttached) void suspendWebAudioGraph()
    }],
    ['error', () => {
      const code = element.error?.code ?? 0
      const message = element.error?.message || `HTMLAudio media error (code ${code})`
      report('error', message, element)
    }],
  ]
  for (const [type, listener] of listeners) element.addEventListener(type, listener)
  return () => {
    for (const [type, listener] of listeners) element.removeEventListener(type, listener)
  }
}
function createAudioElement(): HTMLAudioElement {
  const element = new Audio()
  element.preload = 'none'
  detachAudioEvents = bindAudioEvents(element)
  return element
}

audio = createAudioElement()

// Publish the real media clock to Go at a fixed 100ms cadence while playing.
// The desktop lyrics window consumes this snapshot directly; it must not
// extrapolate playback time independently.
let playbackTimeSyncInFlight = false

function playbackTimeSyncTick() {
  if (htmlAudioMemoryDiagnosticsEnabled) htmlAudioDiagTimerTicks++
  if (disposed || !activeSession || audio.paused || audio.ended) return
  if (playbackTimeSyncInFlight) {
    if (htmlAudioMemoryDiagnosticsEnabled) htmlAudioDiagTicksSkippedInFlight++
    return
  }

  // Never queue multiple 100ms clock updates in the Wails bridge. If one
  // report takes longer than the interval, skip ticks and send the latest
  // playback position after the current request settles.
  if (htmlAudioMemoryDiagnosticsEnabled && htmlAudioDiagTimeupdateMode === 'local') {
    htmlAudioDiagLocalTicks++
    return
  }

  playbackTimeSyncInFlight = true
    const request = report('timeupdate')
  if (!request) {
    playbackTimeSyncInFlight = false
    return
  }
  void request.then(
    () => {
      if (htmlAudioMemoryDiagnosticsEnabled) {
        htmlAudioDiagBindingCallsResolved++
        if (htmlAudioDiagTimeupdateMode === 'binding-only') htmlAudioDiagBindingOnlyCallsResolved++
        htmlAudioDiagBindingInFlight--
      }
      playbackTimeSyncInFlight = false
    },
    error => {
      if (htmlAudioMemoryDiagnosticsEnabled) {
        htmlAudioDiagBindingCallsRejected++
        if (htmlAudioDiagTimeupdateMode === 'binding-only') htmlAudioDiagBindingOnlyCallsRejected++
        htmlAudioDiagBindingInFlight--
      }
      logPollingError('HTMLAudio state bridge failed', error)
      playbackTimeSyncInFlight = false
    },
  )
}

function startPlaybackTimeSyncPolling() {
  if (disposed || playbackTimeSyncTimer !== null) return
  playbackTimeSyncTimer = window.setInterval(playbackTimeSyncTick, 100)
}

function stopPlaybackTimeSyncPolling() {
  if (playbackTimeSyncTimer === null) return
  window.clearInterval(playbackTimeSyncTimer)
  playbackTimeSyncTimer = null
}

let playbackTimeSyncTimer: number | null = null

if (htmlAudioMemoryDiagnosticsEnabled) {
  Object.defineProperty(window, '__myLiveHubMusicMemoryDiagnosticsGo', {
    configurable: false,
    value: () => MusicService.GetHTMLAudioMemoryDiagnosticSnapshot(),
  })
  Object.defineProperty(window, '__myLiveHubMusicMemoryDiagnostics', {
    configurable: false,
    value: () => ({
      timer_ticks: htmlAudioDiagTimerTicks,
      ticks_skipped_in_flight: htmlAudioDiagTicksSkippedInFlight,
      report_attempts: htmlAudioDiagReportAttempts,
      native_messages_sent: htmlAudioDiagNativeMessagesSent,
      native_messages_failed: htmlAudioDiagNativeMessagesFailed,
      report_returned_null: htmlAudioDiagReportReturnedNull,
      binding_calls_started: htmlAudioDiagBindingCallsStarted,
      binding_calls_resolved: htmlAudioDiagBindingCallsResolved,
      binding_calls_rejected: htmlAudioDiagBindingCallsRejected,
      binding_in_flight_current: htmlAudioDiagBindingInFlight,
      binding_in_flight_peak: htmlAudioDiagBindingInFlightPeak,
      start_requested: htmlAudioDiagStartRequested,
      start_completed: htmlAudioDiagStartCompleted,
      start_error: htmlAudioDiagStartError,
      pause_audio: () => audio.pause(),
      set_playback_rate: (rate: number) => {
        if (!Number.isFinite(rate) || rate < 0.5 || rate > 16) throw new Error('playback rate must be between 0.5x and 16x')
        audio.playbackRate = rate
        return audio.playbackRate
      },
      stop_polling: () => {
        if (playbackTimeSyncTimer !== null) {
          window.clearInterval(playbackTimeSyncTimer)
          playbackTimeSyncTimer = null
        }
      },
      start_polling: () => startPlaybackTimeSyncPolling(),
      set_mode: (mode: 'full' | 'binding-only' | 'local') => { htmlAudioDiagTimeupdateMode = mode },
      set_transport: (transport: 'native' | 'http-binding') => { htmlAudioDiagForceHTTPBinding = transport === 'http-binding' },
      timeupdate_mode: htmlAudioDiagTimeupdateMode,
      noop_calls_started: htmlAudioDiagNoopCallsStarted,
      noop_calls_resolved: htmlAudioDiagNoopCallsResolved,
      noop_calls_rejected: htmlAudioDiagNoopCallsRejected,
      local_ticks: htmlAudioDiagLocalTicks,
      binding_only_calls_started: htmlAudioDiagBindingOnlyCallsStarted,
      binding_only_calls_resolved: htmlAudioDiagBindingOnlyCallsResolved,
      binding_only_calls_rejected: htmlAudioDiagBindingOnlyCallsRejected,
      audio_paused: audio.paused,
      audio_ended: audio.ended,
      audio_current_time: Number.isFinite(audio.currentTime) ? audio.currentTime : 0,
      audio_duration: Number.isFinite(audio.duration) ? audio.duration : 0,
      audio_ready_state: audio.readyState,
      audio_network_state: audio.networkState,
    }),
  })
}

// Once MediaElementAudioSourceNode is created, that media element cannot be
// returned to native output. Disabling DSP therefore replaces the element,
// rather than leaving a disconnected Web Audio node that would mute playback.
function isAudioContextClosed(context: AudioContext): boolean {
  return context.state === 'closed'
}

function isAudioContextSuspended(context: AudioContext): boolean {
  return context.state === 'suspended'
}

async function closeAudioContext(context: AudioContext): Promise<boolean> {
  if (isAudioContextClosed(context)) return true
  try {
    const closeOperation = context.close()
    // A timeout does not cancel close(). If it completes later, native playback
    // can safely re-enable normalization for a subsequent track.
    void closeOperation.then(() => {
      if (isAudioContextClosed(context)) audioContextShutdownUncertain = false
    }).catch(() => {})
    await withAudioOperationTimeout(
      closeOperation,
      AUDIO_CONTEXT_CLOSE_TIMEOUT_MS,
      'AudioContext.close',
    )
    if (isAudioContextClosed(context)) return true
    audioContextShutdownUncertain = true
    return false
  } catch (error) {
    if (isAudioContextClosed(context)) return true
    // Do not create a replacement graph while the previous context may still
    // own native audio resources. The close promise remains observed above.
    audioContextShutdownUncertain = true
    console.warn('failed to close music AudioContext; normalization disabled until closure completes:', error)
    return false
  }
}

async function disposeAudioWorkletNode(node: AudioWorkletNode | null): Promise<boolean> {
  if (!node) return true
  const port = node.port
  let timeoutID: number | undefined
  let handler: ((event: MessageEvent) => void) | null = null
  const acknowledgement = new Promise<boolean>(resolve => {
    handler = event => {
      if ((event.data as { type?: string } | null)?.type === 'disposed') resolve(true)
    }
    port.addEventListener('message', handler)
    try {
      port.start()
      port.postMessage({ type: 'dispose' })
    } catch {
      resolve(false)
    }
  })

  try {
    return await Promise.race([
      acknowledgement,
      new Promise<boolean>(resolve => {
        timeoutID = window.setTimeout(() => resolve(false), AUDIO_WORKLET_DISPOSE_TIMEOUT_MS)
      }),
    ])
  } finally {
    if (timeoutID !== undefined) window.clearTimeout(timeoutID)
    if (handler) port.removeEventListener('message', handler)
    try { port.close() } catch { /* already closed */ }
  }
}

async function releaseWebAudioGraph() {
  const context = audioContext
  const source = mediaSource
  const normalizer = normalizerNode
  const gain = outputGain

  // Clear shared references first so no later command can reuse a graph that
  // is already being torn down.
  mediaSource = null
  normalizerNode = null
  outputGain = null
  audioContext = null
  webAudioAttached = false

  const workletDisposed = await disposeAudioWorkletNode(normalizer)
  if (!workletDisposed && normalizer) {
    console.warn('music AudioWorklet did not acknowledge disposal before its timeout')
  }
  try { source?.disconnect() } catch { /* already disconnected */ }
  try { normalizer?.disconnect() } catch { /* already disconnected */ }
  try { gain?.disconnect() } catch { /* already disconnected */ }

  if (context) await closeAudioContext(context)
}

// Keep one AudioContext, MediaElementAudioSourceNode and Worklet graph for
// the lifetime of the normalization mode. Reusing the same media element and
// source node across src changes avoids per-track native object accumulation.
async function suspendWebAudioGraphInternal(): Promise<boolean> {
  const context = audioContext
  if (!context) return true
  if (isAudioContextClosed(context)) return false
  if (isAudioContextSuspended(context)) return true
  try {
    await withAudioOperationTimeout(
      context.suspend(),
      AUDIO_OPERATION_TIMEOUT_MS,
      'AudioContext.suspend',
    )
    return isAudioContextSuspended(context)
  } catch (error) {
    console.warn('failed to suspend music AudioContext:', error)
    return false
  }
}

async function replaceAudioElementForTrackInternal(): Promise<boolean> {
  audio.pause()
  audio.removeAttribute('src')
  audio.load()

  if (webAudioAttached && !(await suspendWebAudioGraphInternal())) {
    throw new Error('music AudioContext could not be suspended before track replacement')
  }
  if (disposed) return false

  // Keep the existing HTMLAudioElement attached to its original
  // MediaElementAudioSourceNode. A new src is loaded into that same element
  // by execute(load), so no per-track AudioContext/source/worklet is created.
  audio.volume = 1
  return true
}

function restoreAudioSourceAfterGraphRelease(sourceURL: string, position: number) {
  if (!sourceURL) return
  const replacement = audio
  if (position > 0) {
    const restoreState = { element: replacement, position }
    pendingAudioPositionRestore = restoreState
    const restorePosition = () => {
      if (audio !== replacement || pendingAudioPositionRestore !== restoreState) return
      try {
        replacement.currentTime = Number.isFinite(replacement.duration)
          ? Math.min(replacement.duration, restoreState.position)
          : restoreState.position
        pendingAudioPositionRestore = null
        void report('timeupdate', '', replacement)
      } catch { /* metadata or seek state is not ready yet */ }
    }
    if (replacement.readyState >= HTMLMediaElement.HAVE_METADATA) restorePosition()
    else replacement.addEventListener('loadedmetadata', restorePosition, { once: true })
  }
  replacement.src = sourceURL
  if (pendingAudioPositionRestore?.element === replacement) {
    try { replacement.currentTime = pendingAudioPositionRestore.position } catch { /* metadata is not ready yet */ }
  }
  replacement.load()
}

function replaceAudioElement() {
  pendingAudioPositionRestore = null
  detachAudioEvents?.()
  detachAudioEvents = null
  audio = createAudioElement()
}

async function switchAudioModeInternal(enabled: boolean) {
  if (disposed) return
  if (enabled && audioContextShutdownUncertain) {
    throw new Error('previous AudioContext has not confirmed closure; using native HTMLAudio')
  }
  if (enabled && webAudioAttached) {
    if (!audioContext || audioContext.state === 'closed') {
      await switchAudioModeInternal(false)
      throw new Error('audio context closed; switched back to native HTMLAudio')
    }
    if (audioContext.state === 'suspended') {
      try {
        await withAudioOperationTimeout(audioContext.resume(), AUDIO_OPERATION_TIMEOUT_MS, 'AudioContext.resume')
      } catch (error) {
        // We are already inside the serialized transition. Calling the public
        // switchAudioMode() here would enqueue behind this transition and
        // deadlock the transition chain.
        await switchAudioModeInternal(false)
        throw new Error('audio context resume failed; switched back to native HTMLAudio', { cause: error })
      }
    }
    return
  }
  if (!enabled && !webAudioAttached) {
    audio.removeAttribute('crossorigin')
    return
  }

  if (!enabled && webAudioAttached) {
    const previous = audio
    previous.pause()
    previous.removeAttribute('src')
    previous.load()
    await releaseWebAudioGraph()
    if (disposed) return
    replaceAudioElement()
    audio.volume = userVolume
    return
  }

  audio.crossOrigin = 'anonymous'
  const context = new AudioContext({ latencyHint: 'playback' })
  audioContext = context
  try {
    await withAudioOperationTimeout(context.resume(), AUDIO_OPERATION_TIMEOUT_MS, 'AudioContext.resume')
    if (disposed) {
      if (audioContext === context) await releaseWebAudioGraph()
      else await closeAudioContext(context)
      return
    }
    await withAudioOperationTimeout(
      context.audioWorklet.addModule('/music-loudness-worklet.js'),
      AUDIO_OPERATION_TIMEOUT_MS,
      'AudioWorklet.addModule',
    )
    if (disposed) {
      if (audioContext === context) await releaseWebAudioGraph()
      else if (context.state !== 'closed') await context.close().catch(() => {})
      return
    }

    const source = context.createMediaElementSource(audio)
    mediaSource = source
    webAudioAttached = true

    const normalizer = new AudioWorkletNode(context, 'mylivehub-loudness-normalizer', {
      numberOfInputs: 1,
      numberOfOutputs: 1,
      channelCount: 2,
      channelCountMode: 'explicit',
      outputChannelCount: [2],
    })
    normalizerNode = normalizer
    const gainNode = context.createGain()
    outputGain = gainNode
    gainNode.gain.value = userVolume
    source.connect(normalizer)
    normalizer.connect(gainNode)
    gainNode.connect(context.destination)
    audio.volume = 1
  } catch (error) {
    if (disposed) {
      if (audioContext === context) await releaseWebAudioGraph()
      else if (context.state !== 'closed') await context.close().catch(() => {})
      return
    }

    if (mediaSource && audioContext === context) {
      try {
        // If source creation succeeded, this element can no longer use native
        // output. Build a minimal bypass graph rather than leaving it silent.
        try { mediaSource.disconnect() } catch { /* already disconnected */ }
        try { normalizerNode?.disconnect() } catch { /* already disconnected */ }
        try { outputGain?.disconnect() } catch { /* already disconnected */ }
        normalizerNode = null
        const bypassGain = context.createGain()
        bypassGain.gain.value = userVolume
        mediaSource.connect(bypassGain)
        bypassGain.connect(context.destination)
        outputGain = bypassGain
        audio.volume = 1
        webAudioAttached = true
        console.error('normalizer graph failed; using Web Audio bypass', error)
        return
      } catch (fallbackError) {
        await releaseWebAudioGraph()
        const previous = audio
        previous.pause()
        previous.removeAttribute('src')
        previous.load()
        replaceAudioElement()
        audio.volume = userVolume
        throw new AggregateError(
          [error, fallbackError],
          'loudness normalizer and Web Audio bypass initialisation both failed',
        )
      }
    }

    await releaseWebAudioGraph()
    audio.removeAttribute('crossorigin')
    throw error
  }
}
let audioModeTransition: Promise<void> = Promise.resolve()

// Suspend/resume participates in the same transition chain as graph creation
// and destruction, preventing a track change from racing a mode toggle.
function suspendWebAudioGraph(): Promise<boolean> {
  const transition = audioModeTransition.then(
    () => suspendWebAudioGraphInternal(),
    () => suspendWebAudioGraphInternal(),
  )
  audioModeTransition = transition.then(() => {}, () => {})
  return transition
}

function replaceAudioElementForTrack(): Promise<boolean> {
  const transition = audioModeTransition.then(
    () => replaceAudioElementForTrackInternal(),
    () => replaceAudioElementForTrackInternal(),
  )
  audioModeTransition = transition.then(() => {}, () => {})
  return transition
}

// All callers share one transition chain. In particular, the source-preview
// gesture and the Go playback command must never initialise two graphs for
// the same HTMLAudioElement concurrently.
function switchAudioMode(enabled: boolean): Promise<void> {
  const transition = audioModeTransition.then(
    () => switchAudioModeInternal(enabled),
    () => switchAudioModeInternal(enabled),
  )
  audioModeTransition = transition.catch(() => {})
  return transition
}

export function getHTMLAudioVolume(): number {
  return Math.round(userVolume * 100)
}

export function getHTMLAudioLastAudibleVolume(): number {
  return Math.round(lastAudibleVolume * 100)
}

export async function prepareHTMLAudioForLoudnessNormalization() {
  await switchAudioMode(true)
}

function startAudioPlayback(sessionID: number) {
  logPlaybackTrace('HTMLAudio play()调用开始', { session_id: sessionID, ready_state: audio.readyState, network_state: audio.networkState })
  void audio.play().then(() => {
    if (!disposed && activeSession === sessionID) {
      logPlaybackTrace('HTMLAudio play() Promise已兑现', { session_id: sessionID, paused: audio.paused, ended: audio.ended, ready_state: audio.readyState })
    }
  }).catch(reason => {
    if (disposed || activeSession !== sessionID) return
    if (reason instanceof DOMException && reason.name === 'AbortError') return
    const message = reason instanceof Error ? reason.message : String(reason)
    // Only a genuine browser autoplay-policy rejection is an autoplay block.
    // Network/HTTP/media failures must reach Go's signed-URL refresh path.
    if (reason instanceof DOMException && reason.name === 'NotAllowedError') {
      report('autoplayblocked', message)
    } else {
      report('error', message)
    }
  })
}

async function execute(command: Command) {
  if (disposed || !command) return
  if (command.command === 'load') {
    stopPlaybackTimeSyncPolling()
    pendingAudioPositionRestore = null
    activeSession = 0
    try {
      // Preserve the prewarmed element and reuse the same media element,
      // source node and DSP graph for every normalized track.
      if (webAudioAttached && command.loudness_normalization === true && mediaElementHasLoadedTrack) {
        await replaceAudioElementForTrack()
      } else if (webAudioAttached && command.loudness_normalization !== true) {
        await switchAudioMode(false)
      } else {
        audio.pause()
        audio.removeAttribute('src')
        audio.load()
      }
      await switchAudioMode(command.loudness_normalization === true)
    } catch (error) {
      console.error('loudness normalization initialisation failed; keeping media audible through native playback', error)
    }
    if (disposed || latestLoadSession !== command.session_id) {
      logPlaybackTrace('HTMLAudio旧加载命令已丢弃', { session_id: command.session_id, latest_load_session: latestLoadSession, disposed })
      return
    }
    mediaElementHasLoadedTrack = true
    if (command.loudness_normalization) normalizerNode?.port.postMessage({ type: 'reset' })
    activeSession = command.session_id
    userVolume = Math.min(1, Math.max(0, command.volume ?? userVolume))
    rememberAudibleVolume(userVolume)
    audio.volume = webAudioAttached ? 1 : userVolume
    if (outputGain) outputGain.gain.value = userVolume
    audio.src = command.resource.url
    const requestedTime = Math.max(0, (command.position_ms ?? 0) / 1000)
    if (requestedTime > 0) audio.currentTime = requestedTime
    audio.load()
    logPlaybackTrace('HTMLAudio加载命令已执行', {
      session_id: command.session_id,
      track_id: (command.track as any)?.id ?? '',
      track: (command.track as any)?.title ?? '',
      source_id: (command.track as any)?.source_id ?? '',
      autoplay: command.autoplay !== false,
      ready_state: audio.readyState,
      network_state: audio.networkState,
      src_present: Boolean(audio.getAttribute('src')),
    })
    if (command.autoplay !== false) startAudioPlayback(command.session_id)
    return
  }
  if (command.command === 'volume' && command.session_id === 0) {
    userVolume = Math.min(1, Math.max(0, command.volume ?? userVolume))
    rememberAudibleVolume(userVolume)
    if (webAudioAttached && outputGain) outputGain.gain.value = userVolume
    else audio.volume = userVolume
    return
  }
  if (command.session_id !== activeSession) return
  switch (command.command) {
    case 'play': {
      const sourceURL = audio.currentSrc || audio.src
      const position = Number.isFinite(audio.currentTime) ? audio.currentTime : 0
      try {
        await switchAudioMode(command.loudness_normalization === true)
      } catch (error) {
        if (command.loudness_normalization !== true) throw error
        await switchAudioMode(false)
        if (sourceURL && !audio.getAttribute('src')) {
          restoreAudioSourceAfterGraphRelease(sourceURL, position)
        }
        console.warn('music normalization is unavailable; continuing with native HTMLAudio', error)
      }
      startAudioPlayback(activeSession)
      break
    }
    case 'pause':
      // The media event listener reports pause asynchronously. Never let a
      // stalled Go bridge prevent the Web Audio graph from being suspended.
      audio.pause()
      if (webAudioAttached && !(await suspendWebAudioGraph())) {
        const sourceURL = audio.currentSrc || audio.src
        const position = Number.isFinite(audio.currentTime) ? audio.currentTime : 0
        await switchAudioMode(false)
        if (disposed || !sourceURL) break
        restoreAudioSourceAfterGraphRelease(sourceURL, position)
      }
      break
    case 'stop':
      stopPlaybackTimeSyncPolling()
      pendingAudioPositionRestore = null
      activeSession = 0
      audio.pause()
      audio.removeAttribute('src')
      audio.load()
      if (webAudioAttached) {
        if (await suspendWebAudioGraph()) {
          audio.volume = 1
        } else {
          // If suspension fails, release the graph rather than leave an idle
          // Worklet running. The next normalized track can rebuild it safely.
          await switchAudioMode(false)
        }
      }
      if (!webAudioAttached) audio.volume = userVolume
      break
    case 'seek': {
      const requestedTime = Math.max(0, (command.position_ms ?? 0) / 1000)
      if (pendingAudioPositionRestore?.element === audio) {
        pendingAudioPositionRestore.position = requestedTime
        try {
          audio.currentTime = Number.isFinite(audio.duration)
            ? Math.min(audio.duration, requestedTime)
            : requestedTime
        } catch { /* loadedmetadata callback will apply the latest pending seek */ }
      } else {
        audio.currentTime = Number.isFinite(audio.duration)
          ? Math.min(audio.duration, requestedTime)
          : requestedTime
      }
      break
    }
    case 'loudness-normalization':
      // The Go bridge reloads the active track with a new transport URL and
      // session so mode changes preserve position and paused/playing state.
      break
    case 'volume':
      userVolume = Math.min(1, Math.max(0, command.volume ?? userVolume))
      rememberAudibleVolume(userVolume)
      if (webAudioAttached && outputGain) outputGain.gain.value = userVolume
      else audio.volume = userVolume
      break
  }
}

const MAX_PENDING_AUDIO_COMMANDS = 64
const pendingCommands: Command[] = []
let commandDrainRunning = false
let latestLoadSession = 0
let commandQueueOverflowReported = false

function compactPendingCommands(command: Command) {
  if (command.command === 'load') {
    // A newer load supersedes every command that has not started yet.
    pendingCommands.length = 0
    latestLoadSession = command.session_id
    return
  }

  const replaceable = command.command === 'volume'
    || command.command === 'seek'
    || command.command === 'loudness-normalization'
  const playbackState = command.command === 'play' || command.command === 'pause'

  if (replaceable || playbackState) {
    for (let index = pendingCommands.length - 1; index >= 0; index--) {
      const pending = pendingCommands[index]
      if (pending.session_id !== command.session_id) continue
      if (pending.command === command.command
        || (playbackState && (pending.command === 'play' || pending.command === 'pause'))) {
        pendingCommands.splice(index, 1)
      }
    }
  } else if (command.command === 'stop') {
    // Keep a queued load for this session so a stop received before that load
    // starts is still applied after the session becomes active.
    for (let index = pendingCommands.length - 1; index >= 0; index--) {
      const pending = pendingCommands[index]
      if (pending.session_id === command.session_id && pending.command !== 'load') {
        pendingCommands.splice(index, 1)
      }
    }
  }
}

function enqueueAudioCommand(command: Command) {
  if (disposed || !command) return
  if (command.command === 'load') {
    logPlaybackTrace('HTMLAudio收到加载命令', {
      session_id: command.session_id,
      track_id: (command.track as any)?.id ?? '',
      track: (command.track as any)?.title ?? '',
      source_id: (command.track as any)?.source_id ?? '',
      pending_before: pendingCommands.length,
      drain_running: commandDrainRunning,
    })
  }
  compactPendingCommands(command)

  if (pendingCommands.length >= MAX_PENDING_AUDIO_COMMANDS) {
    // Keep the queue bounded even if a browser audio operation never settles.
    // Prefer dropping stale/coalescible state updates; never discard a load
    // ahead of commands for its session.
    let removable = pendingCommands.findIndex(item =>
      item.command === 'volume'
      || item.command === 'seek'
      || item.command === 'play'
      || item.command === 'pause'
      || item.command === 'loudness-normalization',
    )
    if (removable < 0) removable = pendingCommands.findIndex(item => item.command === 'stop')
    if (removable >= 0) pendingCommands.splice(removable, 1)
    else {
      if (!commandQueueOverflowReported) {
        console.error('HTMLAudio command queue is full; newest command was rejected')
        commandQueueOverflowReported = true
      }
      return
    }
  }

  pendingCommands.push(command)
  if (pendingCommands.length < MAX_PENDING_AUDIO_COMMANDS / 2) commandQueueOverflowReported = false
  void drainAudioCommands()
}

async function drainAudioCommands() {
  if (commandDrainRunning || disposed) return
  commandDrainRunning = true
  try {
    while (pendingCommands.length > 0 && !disposed) {
      const command = pendingCommands.shift()!
      if (pendingCommands.length < MAX_PENDING_AUDIO_COMMANDS / 2) commandQueueOverflowReported = false
      try {
        await execute(command)
      } catch (error) {
        // One rejected command must not poison the remaining command queue.
        logPlaybackTrace('HTMLAudio命令执行失败', { command: command.command, session_id: command.session_id, error: error instanceof Error ? error.message : String(error) })
        console.error('HTMLAudio command failed', error)
      }
    }
  } finally {
    commandDrainRunning = false
    if (pendingCommands.length > 0 && !disposed) void drainAudioCommands()
  }
}

const unsubscribe = Events.On('music:html-audio:command', event => {
  enqueueAudioCommand(event.data as Command)
})

// The Wails event listener must exist before Go emits the diagnostic load command.
// Trigger playback from this real Renderer module, after subscribing to the command.
if (htmlAudioMemoryDiagnosticsEnabled) {
  htmlAudioDiagStartRequested = true
  const mediaURL = String(import.meta.env.VITE_MUSIC_MEMORY_DIAGNOSTICS_MEDIA_URL ?? '')
  void MusicService.StartHTMLAudioMemoryDiagnostic(mediaURL).then(() => {
    htmlAudioDiagStartCompleted = true
  }).catch(error => {
    htmlAudioDiagStartError = error instanceof Error ? error.message : String(error)
    console.error('HTMLAudio memory diagnostic startup failed', error)
  })
}

export function disposeHTMLAudioForShutdown() {
  if (disposed) return
  disposed = true
  stopPlaybackTimeSyncPolling()
  unsubscribe()
  pendingCommands.length = 0
  activeSession = 0
  detachAudioEvents?.()
  detachAudioEvents = null
  audio.pause()
  audio.removeAttribute('src')
  audio.load()
  void releaseWebAudioGraph()
}
