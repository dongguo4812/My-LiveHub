const port = Number(process.argv[2] || 9222)
const phaseASeconds = Number(process.argv[3] || 120)
const phaseBSeconds = Number(process.argv[4] || 0)
const phaseA2Seconds = Number(process.argv[5] || 0)
const phaseMode = process.argv[7] || 'full'
if (!['full', 'local', 'stopped', 'paused', 'warmup-native', 'lyrics-overlay', 'full-lyrics-overlay', 'full-lyrics-overlay-poll-ab', 'full-lyrics-overlay-poll-on', 'full-lyrics-overlay-main-poll-off', 'full-lyrics-overlay-main-global-poll-off', 'full-lyrics-overlay-overlay-poll-off', 'http-binding'].includes(phaseMode)) throw new Error(`unsupported phase mode: ${phaseMode}`)
const outputPath = process.argv[6]
if (!outputPath) throw new Error('output path is required')
const durationSeconds = phaseASeconds + (phaseBSeconds * 2) + phaseA2Seconds
const fs = await import('node:fs/promises')
const traceEvents = []
let traceCompleteResolve
const traceComplete = new Promise(resolve => { traceCompleteResolve = resolve })

const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
let targets = []
let target
const targetDeadline = Date.now() + 30000
while (Date.now() < targetDeadline) {
  const targetsResponse = await fetch(`http://127.0.0.1:${port}/json/list`)
  if (!targetsResponse.ok) throw new Error(`CDP target listing failed: HTTP ${targetsResponse.status}`)
  targets = await targetsResponse.json()
  target = targets.find(item => item.type === 'page' && item.title === 'My-LiveHub')
  if (target?.webSocketDebuggerUrl) break
  await wait(500)
}
if (!target?.webSocketDebuggerUrl) throw new Error(`Real My-LiveHub main-window target not found after CDP became available: ${JSON.stringify(targets)}`)

const ws = new WebSocket(target.webSocketDebuggerUrl)
await new Promise((resolve, reject) => {
  ws.addEventListener('open', resolve, { once: true })
  ws.addEventListener('error', reject, { once: true })
})
if (phaseMode === 'full-lyrics-overlay' || phaseMode === 'full-lyrics-overlay-poll-ab' || phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off' || phaseMode === 'full-lyrics-overlay-overlay-poll-off') {
  const request = async (id, method, params = {}) => {
    const response = new Promise((resolve, reject) => {
      const listener = event => {
        const message = JSON.parse(event.data)
        if (message.id !== id) return
        ws.removeEventListener('message', listener)
        if (message.error) reject(new Error(message.error.message))
        else resolve(message.result)
      }
      ws.addEventListener('message', listener)
    })
    ws.send(JSON.stringify({ id, method, params }))
    return response
  }
  await request(9001, 'Runtime.enable')
  await request(9002, 'Page.enable')
  await request(9003, 'Page.navigate', { url: 'http://wails.localhost/#/music' })
  const hookDeadline = Date.now() + 30000
  let opened = false
  while (Date.now() < hookDeadline) {
    const result = await request(9004, 'Runtime.evaluate', {
      expression: 'Boolean(window.__myLiveHubOpenLyricsWindowForMemoryTest)',
      returnByValue: true,
    })
    if (result?.result?.value) {
      const call = await request(9005, 'Runtime.evaluate', {
        expression: 'Promise.resolve(window.__myLiveHubOpenLyricsWindowForMemoryTest()).then(() => true)',
        returnByValue: true,
        awaitPromise: true,
      })
      opened = call?.result?.value === true
      break
    }
    await wait(250)
  }
  if (!opened) throw new Error('Could not open desktop lyrics window from the MusicView diagnostic hook')
}
let overlayTarget
let overlayWs
let evaluateOverlay = async () => null
let overlayCdp = async () => { throw new Error('lyrics overlay CDP target unavailable') }
let evaluateMainOpenLyrics = async () => false
if (phaseMode === 'lyrics-overlay' || phaseMode === 'full-lyrics-overlay' || phaseMode === 'full-lyrics-overlay-poll-ab' || phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off' || phaseMode === 'full-lyrics-overlay-overlay-poll-off') {
  const overlayTargetDeadline = Date.now() + 60000
  while (Date.now() < overlayTargetDeadline) {
    const overlayTargets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()
    overlayTarget = overlayTargets.find(item => item.type === 'page' && item.url?.includes('/music/lyrics-overlay'))
    if (overlayTarget?.webSocketDebuggerUrl) break
    await wait(500)
  }
  if (!overlayTarget?.webSocketDebuggerUrl) throw new Error(`Diagnostic desktop lyrics overlay target not found: ${JSON.stringify(overlayTarget)}`)
  overlayWs = new WebSocket(overlayTarget.webSocketDebuggerUrl)
  await new Promise((resolve, reject) => {
    overlayWs.addEventListener('open', resolve, { once: true })
    overlayWs.addEventListener('error', reject, { once: true })
  })
  let overlayNextId = 0
  const overlayPending = new Map()
  overlayWs.addEventListener('message', event => {
    const message = JSON.parse(event.data)
    if (message.method === 'Tracing.dataCollected') {
      for (const item of message.params?.value || []) {
        const category = String(item.cat || '')
        const name = String(item.name || '')
        if (category.includes('memory-infra') || category === 'memory' || /memory|dump/i.test(name) ||
            name === 'process_name' || name === 'thread_name') {
          traceEvents.push(item)
        }
      }
      return
    }
    if (message.method === 'Tracing.tracingComplete') {
      traceCompleteResolve(message.params || {})
      return
    }
    if (!message.id || !overlayPending.has(message.id)) return
    const { resolve, reject } = overlayPending.get(message.id)
    overlayPending.delete(message.id)
    if (message.error) reject(new Error(message.error.message))
    else resolve(message.result)
  })
  overlayCdp = function (method, params = {}) {
    const id = ++overlayNextId
    return new Promise((resolve, reject) => {
      overlayPending.set(id, { resolve, reject })
      overlayWs.send(JSON.stringify({ id, method, params }))
    })
  }
  evaluateOverlay = async function (expression) {
    const response = await overlayCdp('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
    if (response.exceptionDetails) throw new Error(response.exceptionDetails.text || 'Overlay CDP evaluation failed')
    return response.result?.value
  }
  await overlayCdp('Runtime.enable')
  await overlayCdp('HeapProfiler.enable')
  await overlayCdp('Performance.enable')
  const overlayHookDeadline = Date.now() + 60000
  while (Date.now() < overlayHookDeadline) {
    const ready = await evaluateOverlay(`Boolean(window.__myLiveHubLyricsMemoryDiagnostics)`)
    if (ready) break
    await wait(500)
  }
  if (!(await evaluateOverlay(`Boolean(window.__myLiveHubLyricsMemoryDiagnostics)`))) {
    throw new Error('Desktop lyrics overlay memory diagnostic hook did not become ready')
  }
}
let nextId = 0
const pending = new Map()
ws.addEventListener('message', event => {
  const message = JSON.parse(event.data)
  if (message.method === 'Tracing.dataCollected') {
    for (const item of message.params?.value || []) {
      const category = String(item.cat || '')
      const name = String(item.name || '')
      if (category.includes('memory-infra') || category === 'memory' || /memory|dump/i.test(name) || name === 'process_name' || name === 'thread_name') {
        traceEvents.push(item)
      }
    }
    return
  }
  if (message.method === 'Tracing.tracingComplete') {
    traceCompleteResolve(message.params || {})
    return
  }
  if (!message.id || !pending.has(message.id)) return
  const { resolve, reject } = pending.get(message.id)
  pending.delete(message.id)
  if (message.error) reject(new Error(message.error.message))
  else resolve(message.result)
})
function cdp(method, params = {}) {
  const id = ++nextId
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject })
    ws.send(JSON.stringify({ id, method, params }))
  })
}
async function evaluate(expression) {
  const response = await cdp('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
  if (response.exceptionDetails) throw new Error(response.exceptionDetails.text || 'CDP evaluation failed')
  return response.result?.value
}

try {
  await cdp('Runtime.enable')
  const version = await (await fetch(`http://127.0.0.1:${port}/json/version`)).json()
  const browserWs = new WebSocket(version.webSocketDebuggerUrl)
  await new Promise((resolve, reject) => {
    browserWs.addEventListener('open', resolve, { once: true })
    browserWs.addEventListener('error', reject, { once: true })
  })
  let browserMessageId = 0
  const browserPending = new Map()
  browserWs.addEventListener('message', event => {
    const message = JSON.parse(event.data)
    if (!message.id || !browserPending.has(message.id)) return
    const { resolve, reject } = browserPending.get(message.id)
    browserPending.delete(message.id)
    if (message.error) reject(new Error(message.error.message))
    else resolve(message.result)
  })
  const browserCdp = (method, params = {}) => {
    const id = ++browserMessageId
    return new Promise((resolve, reject) => {
      browserPending.set(id, { resolve, reject })
      browserWs.send(JSON.stringify({ id, method, params }))
    })
  }
  let rendererProcesses
  let chromiumProcesses
  try {
    const processInfo = await browserCdp('SystemInfo.getProcessInfo')
    chromiumProcesses = processInfo.processInfo || []
    rendererProcesses = chromiumProcesses.filter(item => item.type === 'renderer')
  } finally { browserWs.close() }
  if (rendererProcesses.length === 0) throw new Error('CDP browser endpoint did not report a Chromium Renderer PID')
  await fs.writeFile(outputPath + '.pids.json', JSON.stringify(chromiumProcesses, null, 2))
  const samples = []
  const phaseBoundaries = []
  const unsupported = []
  let traceStarted = false
let appPollingAtStop = null
  const startedAt = Date.now()
  const phases = phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off'
    ? [{ name: phaseMode === 'full-lyrics-overlay-main-global-poll-off' ? 'A-main-global-polls-off' : 'A-main-binding-poll-off', seconds: phaseASeconds, mode: 'full', polling: true, lyricsPolling: true }]
    : phaseMode === 'full-lyrics-overlay-overlay-poll-off'
      ? [{ name: 'A-lyrics-binding-poll-off', seconds: phaseASeconds, mode: 'full', polling: true, lyricsPolling: false }]
    : phaseMode === 'full-lyrics-overlay-poll-on'
      ? [{ name: 'A-binding-polls-on', seconds: phaseASeconds, mode: 'full', polling: true, lyricsPolling: true }]
    : phaseMode === 'full-lyrics-overlay-poll-ab'
    ? [
        { name: 'A-lyrics-poll-on', seconds: phaseASeconds, mode: 'full', polling: true, lyricsPolling: true },
        { name: 'B-lyrics-poll-off', seconds: phaseA2Seconds, mode: 'full', polling: true, lyricsPolling: false },
      ].filter(phase => phase.seconds > 0)
    : phaseMode === 'http-binding'
    ? [{ name: 'A1-http-binding', seconds: phaseASeconds, mode: 'full', polling: true }]
    : phaseMode === 'local'
    ? [{ name: 'C-local', seconds: phaseASeconds, mode: 'local', polling: true }]
    : phaseMode === 'stopped'
      ? [{ name: 'D-stopped', seconds: phaseASeconds, mode: 'local', polling: false }]
      : phaseMode === 'paused'
        ? [{ name: 'E-paused', seconds: phaseASeconds, mode: 'local', polling: false }]
         : phaseMode === 'lyrics-overlay'
          ? [{ name: 'lyrics-overlay-binding', seconds: phaseASeconds, mode: 'local', polling: false }]
          : phaseMode === 'warmup-native'
          ? [
              { name: 'D-stopped-warmup', seconds: phaseASeconds, mode: 'local', polling: false },
              { name: 'A1-full', seconds: phaseA2Seconds, mode: 'full', polling: true },
            ]
    : [
        { name: 'A1-full', seconds: phaseASeconds, mode: 'full', polling: true },
        { name: 'B-binding-only', seconds: phaseBSeconds, mode: 'binding-only', polling: true },
        { name: 'C-local', seconds: phaseBSeconds, mode: 'local', polling: true },
        { name: 'A2-full', seconds: phaseA2Seconds, mode: 'full', polling: true },
      ].filter(phase => phase.seconds > 0)
  const endAt = startedAt + durationSeconds * 1000 + 60000
  let phaseIndex = 0
  let phaseStartedAt = startedAt
  async function cdpOptional(method, params = {}) {
    try { return { supported: true, result: await cdp(method, params) } }
    catch (error) {
      unsupported.push({ method, error: String(error.message || error) })
      return { supported: false, error: String(error.message || error) }
    }
  }
  async function overlayCdpOptional(method, params = {}) {
    try { return { supported: true, result: await overlayCdp(method, params) } }
    catch (error) {
      unsupported.push({ method: `lyricsOverlay.${method}`, error: String(error.message || error) })
      return { supported: false, error: String(error.message || error) }
    }
  }
  async function collectBoundary(phase, point) {
    // Force GC in both Renderers before requesting the shared native memory dump.
    // The lyrics overlay previously had no forced-GC boundary, so its Blink/V8
    // allocator growth could not be distinguished from pending garbage.
    const overlayBefore = overlayTarget ? await overlayCdpOptional('Runtime.getHeapUsage') : null
    const overlayGC = overlayTarget ? await overlayCdpOptional('HeapProfiler.collectGarbage') : null
    const overlayAfter = overlayTarget ? await overlayCdpOptional('Runtime.getHeapUsage') : null
    const overlayDom = overlayTarget ? await overlayCdpOptional('Memory.getDOMCounters') : null
    const overlayPerformance = overlayTarget ? await overlayCdpOptional('Performance.getMetrics') : null
    const overlayMetrics = overlayPerformance?.result?.metrics
    const before = await cdpOptional('Runtime.getHeapUsage')
    const gc = await cdpOptional('HeapProfiler.collectGarbage')
    const after = await cdpOptional('Runtime.getHeapUsage')
    const dom = await cdpOptional('Memory.getDOMCounters')
    const performance = await cdpOptional('Performance.getMetrics')
    const metrics = performance.result?.metrics
    const nativeDump = traceStarted
      ? await cdpOptional('Tracing.requestMemoryDump', { levelOfDetail: 'detailed' })
      : { supported: false, error: 'Tracing.start is unavailable' }
    phaseBoundaries.push({
      phase, point, timestamp: Date.now(),
      native_memory_dump: nativeDump.result ?? null,
      heap_before_gc: before.result ?? null,
      forced_gc: gc.supported,
      heap_after_gc: after.result ?? null,
      dom_counters: dom.result ?? null,
      performance_metrics: metrics ? Object.fromEntries(metrics.map(item => [item.name, item.value])) : null,
      lyrics_overlay: overlayTarget ? {
        heap_before_gc: overlayBefore?.result ?? null,
        forced_gc: overlayGC?.supported ?? false,
        heap_after_gc: overlayAfter?.result ?? null,
        dom_counters: overlayDom?.result ?? null,
        performance_metrics: overlayMetrics ? Object.fromEntries(overlayMetrics.map(item => [item.name, item.value])) : null,
      } : null,
    })
  }
  const hookDeadline = Date.now() + 60000
  while (Date.now() < hookDeadline) {
    const ready = await evaluate(`Boolean(window.__myLiveHubMusicMemoryDiagnostics && window.__myLiveHubMusicMemoryDiagnostics().start_completed)`)
    if (ready) break
    await wait(500)
  }
  const hookReady = await evaluate(`Boolean(window.__myLiveHubMusicMemoryDiagnostics && window.__myLiveHubMusicMemoryDiagnostics().start_completed)`)
  if (!hookReady) {
    const state = await evaluate(`Promise.resolve(window.__myLiveHubMusicMemoryDiagnosticsGo?.()).then(go => JSON.stringify({
      href: location.href,
      title: document.title,
      hook_present: Boolean(window.__myLiveHubMusicMemoryDiagnostics),
      diagnostics: window.__myLiveHubMusicMemoryDiagnostics?.() ?? null,
      go,
      audio: [...document.querySelectorAll('audio')].map(item => ({
        paused: item.paused,
        current_time: Number.isFinite(item.currentTime) ? item.currentTime : 0,
        ready_state: item.readyState,
        network_state: item.networkState,
        src: item.currentSrc || item.src,
      })),
    }))`);
    throw new Error(`Production music diagnostic hook/playback did not become ready within 60 seconds: ${state}; targets=${JSON.stringify(targets.map(item => ({ title: item.title, url: item.url, type: item.type }))) }`);
  }
  await cdpOptional('Performance.enable')
  await cdpOptional('HeapProfiler.enable')
  await cdpOptional('Memory.getDOMCounters')
  const traceStart = await cdpOptional('Tracing.start', {
    transferMode: 'ReportEvents',
    traceConfig: {
      recordMode: 'recordContinuously',
      excludedCategories: ['*'],
      includedCategories: ['disabled-by-default-memory-infra', 'blink.user_timing'],
      memoryDumpConfig: { triggers: [] },
    },
  })
  traceStarted = traceStart.supported
  await evaluate(`(() => { const d = window.__myLiveHubMusicMemoryDiagnostics?.(); d?.set_mode?.(${JSON.stringify(phases[0].mode)}); d?.set_transport?.(${JSON.stringify(phaseMode === 'http-binding' ? 'http-binding' : 'native')}); ${phaseMode === 'stopped' || phaseMode === 'paused' || phaseMode === 'warmup-native' || phaseMode === 'lyrics-overlay' ? 'd?.stop_polling?.();' : ''} ${phaseMode === 'paused' ? 'd?.pause_audio?.();' : ''} return true })()`)
  if (phaseMode.startsWith('full-lyrics-overlay-')) {
    if (phaseMode !== 'full-lyrics-overlay-main-global-poll-off') {
      await evaluateOverlay(`window.__myLiveHubLyricsMemoryDiagnostics?.().start_polling?.()`)
    }
    if (phaseMode === 'full-lyrics-overlay-overlay-poll-off') await evaluateOverlay(`window.__myLiveHubLyricsMemoryDiagnostics?.().stop_polling?.()`)
    if (phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off') {
      const ready = await evaluate(`Boolean(window.__myLiveHubMusicViewPollingDiagnostics)`)
      if (!ready) throw new Error('MusicView binding polling diagnostic hook is unavailable')
      await evaluate(`window.__myLiveHubMusicViewPollingDiagnostics().stop_polling()`)
    }
    if (phaseMode === 'full-lyrics-overlay-main-global-poll-off') {
      const appDiagnosticsDeadline = Date.now() + 30000
      let appDiagnosticsReady = false
      while (Date.now() < appDiagnosticsDeadline) {
        appDiagnosticsReady = await evaluate(`Boolean(window.__myLiveHubAppPollingDiagnostics)`)
        if (appDiagnosticsReady) break
        await wait(250)
      }
      if (!appDiagnosticsReady) throw new Error('App global polling diagnostic hook is unavailable')
      await evaluate(`window.__myLiveHubAppPollingDiagnostics().stop_polling()`)
      appPollingAtStop = JSON.parse(await evaluate(`JSON.stringify(window.__myLiveHubAppPollingDiagnostics())`))
      if (appPollingAtStop.core_status_timer_active || !appPollingAtStop.heartbeat_timer_active ||
          appPollingAtStop.heartbeat_native_messages_sent < 1) {
        throw new Error(`Core status polling should be event-driven while the frontend heartbeat timer should send native JSON messages: ${JSON.stringify(appPollingAtStop)}`)
      }
    }
  }
  await collectBoundary(phases[0].name, 'start')
  while (Date.now() <= endAt) {
    const current = phases[phaseIndex]
    if (!current) break
    const elapsedInPhase = Date.now() - phaseStartedAt
    if (elapsedInPhase >= current.seconds * 1000) {
      await collectBoundary(current.name, 'end')
      phaseIndex++
      if (phaseIndex >= phases.length) break
      const next = phases[phaseIndex]
      await evaluate(`(() => { const d = window.__myLiveHubMusicMemoryDiagnostics?.(); d?.set_mode?.(${JSON.stringify(next.mode)}); if (${next.polling}) d?.start_polling?.(); else d?.stop_polling?.(); return true })()`)
      if (phaseMode === 'full-lyrics-overlay-poll-ab') await evaluateOverlay(`window.__myLiveHubLyricsMemoryDiagnostics?.().${next.lyricsPolling ? 'start_polling' : 'stop_polling'}?.()`)
      phaseStartedAt = Date.now()
      await collectBoundary(next.name, 'start')
      continue
    }
    const raw = await evaluate(`Promise.resolve(window.__myLiveHubMusicMemoryDiagnosticsGo?.()).then(go => JSON.stringify({ phase: ${JSON.stringify(current.name)}, diagnostics: window.__myLiveHubMusicMemoryDiagnostics?.() ?? null, music_view_poll: window.__myLiveHubMusicViewPollingDiagnostics?.() ?? null, go, heap_used: performance.memory?.usedJSHeapSize ?? null, heap_total: performance.memory?.totalJSHeapSize ?? null, timestamp: Date.now() }))`)
    const sample = JSON.parse(raw)
    if (phaseMode === 'lyrics-overlay' || phaseMode === 'full-lyrics-overlay' || phaseMode === 'full-lyrics-overlay-poll-ab' || phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off' || phaseMode === 'full-lyrics-overlay-overlay-poll-off') {
      sample.overlay = JSON.parse(await evaluateOverlay(`JSON.stringify(window.__myLiveHubLyricsMemoryDiagnostics?.() ?? null)`))
      if (phaseMode === 'full-lyrics-overlay-main-global-poll-off') sample.app_polling = JSON.parse(await evaluate(`JSON.stringify(window.__myLiveHubAppPollingDiagnostics?.() ?? null)`))
    }
    samples.push(sample)
    process.stdout.write(JSON.stringify(sample) + '\\n')
    await wait(Math.min(10000, Math.max(0, current.seconds * 1000 - (Date.now() - phaseStartedAt))))
  }
  const validSamples = samples.filter(sample => sample.diagnostics)
  if (validSamples.length === 0) throw new Error('Production htmlAudio.ts diagnostic hook is absent in the Wails main Renderer')
  const last = validSamples.at(-1).diagnostics
  if (!last.start_requested || !last.start_completed || last.start_error) {
    throw new Error(`Production Renderer did not complete the Go diagnostic playback command: ${JSON.stringify(last)}`)
  }
  if (phaseMode === 'http-binding') {
    const first = samples[0]?.diagnostics
    const last = samples.at(-1)?.diagnostics
    if (!first || !last || last.binding_calls_started - first.binding_calls_started < 1000 ||
        last.native_messages_sent !== first.native_messages_sent ||
        last.binding_calls_rejected !== first.binding_calls_rejected ||
        last.binding_in_flight_current !== 0) {
      throw new Error(`HTTP binding transport did not run cleanly: ${JSON.stringify({ first, last })}`)
    }
  }
  if (phaseMode === 'paused') {
    if (!last.audio_paused || last.audio_ready_state < 2) throw new Error(`HTMLAudio did not remain paused: ${JSON.stringify(last)}`)
  } else if (last.audio_paused || last.audio_current_time < 5 || last.audio_ready_state < 2) {
    throw new Error(`Production HTMLAudio is not audibly progressing: ${JSON.stringify(last)}`)
  }
  if (phaseMode === 'local' || phaseMode === 'stopped' || phaseMode === 'paused' || phaseMode === 'lyrics-overlay') {
    const firstDiagnostics = validSamples[0].diagnostics
    const timerAdvanced = last.timer_ticks !== firstDiagnostics.timer_ticks
    const localTicksAdvanced = last.local_ticks !== firstDiagnostics.local_ticks
    if ((phaseMode === 'local' && !localTicksAdvanced) ||
        (phaseMode !== 'local' && (timerAdvanced || localTicksAdvanced)) ||
        last.native_messages_sent !== firstDiagnostics.native_messages_sent ||
        last.report_attempts !== firstDiagnostics.report_attempts) {
      throw new Error(`Local/stopped baseline counters changed unexpectedly: ${JSON.stringify({ first: firstDiagnostics, last })}`)
    }
  } else if (phaseMode !== 'http-binding' && (last.native_messages_sent < 10 || last.native_messages_failed !== 0)) {
    throw new Error(`Native WebView2 timeupdate messages did not reconcile: ${JSON.stringify(last)}`)
  }
  if (phaseMode === 'http-binding') {
    if (last.binding_calls_started < 1000 || last.binding_calls_rejected !== 0 ||
        last.binding_in_flight_current !== 0 ||
        last.native_messages_sent !== validSamples[0].diagnostics.native_messages_sent) {
      throw new Error(`Original Wails HTTP binding path did not reconcile: ${JSON.stringify(last)}`)
    }
  } else if (last.binding_calls_started !== 0 || last.binding_in_flight_current !== 0) {
    throw new Error(`Diagnostic soak unexpectedly used Wails HTTP binding: ${JSON.stringify(last)}`)
  }
  if (phaseMode !== 'http-binding' && last.report_attempts !== last.native_messages_sent) {
    throw new Error(`timeupdate report/native message mismatch: ${JSON.stringify(last)}`)
  }
  // Standard CI runs only the short A1 smoke phase. The four-phase
  // isolation assertions apply only when the memory-soak phases were enabled.
  for (const phaseName of phases.map(phase => phase.name)) {
    const phaseSamples = samples.filter(sample => sample.phase === phaseName && sample.diagnostics)
    if (phaseSamples.length < 2) throw new Error(`Insufficient valid samples for ${phaseName}`)
    if (phaseSamples.some(sample => !sample.diagnostics)) throw new Error(`Missing Renderer diagnostics in ${phaseName}`)
    const first = phaseSamples[0].diagnostics
    const final = phaseSamples.at(-1).diagnostics
    if (phaseName === 'B-binding-only' && final.binding_only_calls_started - first.binding_only_calls_started < phaseSamples.length * 5) {
      throw new Error('Same-signature Wails binding-only calls did not run at the expected cadence')
    }
    if (phaseName === 'C-local' && final.local_ticks - first.local_ticks < phaseSamples.length * 5) {
      throw new Error('Renderer-local ticks did not run at the expected cadence')
    }
    if ((phaseName === 'D-stopped' || phaseName === 'D-stopped-warmup' || phaseName === 'lyrics-overlay-binding') && (final.timer_ticks !== first.timer_ticks || final.local_ticks !== first.local_ticks)) {
      throw new Error('Renderer polling timer continued after stop_polling')
    }
    if ((phaseName === 'A1-full' || phaseName === 'A2-full') && final.report_attempts - first.report_attempts < phaseSamples.length * 5) {
      throw new Error(`Real production timeupdate polling did not run during ${phaseName}`)
    }
    if (phaseName === 'A-lyrics-poll-on' || phaseName === 'B-lyrics-poll-off') {
      const firstOverlay = phaseSamples[0].overlay
      const finalOverlay = phaseSamples.at(-1).overlay
      if (!firstOverlay || !finalOverlay || finalOverlay.poll_in_flight !== 0) {
        throw new Error(`Lyrics overlay poll A/B phase did not drain: ${phaseName}; first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
      }
      if (phaseName === 'A-lyrics-poll-on' &&
          (finalOverlay.poll_calls_started - firstOverlay.poll_calls_started < phaseSamples.length * 4 || !finalOverlay.timer_active)) {
        throw new Error(`Lyrics overlay polling failed to run in A phase: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
      }
      if (phaseName === 'B-lyrics-poll-off' &&
          (finalOverlay.poll_calls_started !== firstOverlay.poll_calls_started || finalOverlay.timer_active)) {
        throw new Error(`Lyrics overlay polling continued after stop in B phase: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
      }
    }
    if (phaseName === 'lyrics-overlay-binding') {
      const firstOverlay = phaseSamples[0].overlay
      const finalOverlay = phaseSamples.at(-1).overlay
      if (!firstOverlay || !finalOverlay ||
          finalOverlay.poll_calls_started - firstOverlay.poll_calls_started < phaseSamples.length * 5 ||
          finalOverlay.poll_calls_resolved + finalOverlay.poll_calls_rejected !== finalOverlay.poll_calls_started ||
          finalOverlay.poll_in_flight !== 0 || !finalOverlay.timer_active) {
        throw new Error(`Desktop lyrics 100ms binding polling did not reconcile: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
      }
    }
    if (phaseName === 'E-paused') {
      if (!final.audio_paused || Math.abs(final.audio_current_time - first.audio_current_time) > 0.1) {
        throw new Error('Audio playback advanced during the paused baseline')
      }
    } else if (phaseSamples.at(-1).diagnostics.audio_current_time - phaseSamples[0].diagnostics.audio_current_time < phaseSamples.length * 5) {
      throw new Error(`Audio playback did not continue during ${phaseName}`)
    }
  }
  const firstSample = samples[0]
  const finalSample = samples.at(-1)
  if (phaseMode === 'full-lyrics-overlay-main-global-poll-off') {
    const firstApp = firstSample?.app_polling
    const finalApp = finalSample?.app_polling
    if (!appPollingAtStop || !firstApp || !finalApp ||
        firstApp.core_status_timer_active || finalApp.core_status_timer_active ||
        !firstApp.heartbeat_timer_active || !finalApp.heartbeat_timer_active ||
        firstApp.core_status_calls !== finalApp.core_status_calls ||
        finalApp.heartbeat_calls - firstApp.heartbeat_calls < samples.length / 2 ||
        finalApp.heartbeat_native_messages_sent - firstApp.heartbeat_native_messages_sent < samples.length / 2) {
      throw new Error(`Core status polling was not replaced by change notifications and frontend heartbeat did not use native JSON messages: stop=${JSON.stringify(appPollingAtStop)} first=${JSON.stringify(firstApp)} final=${JSON.stringify(finalApp)}`)
    }
  }
  if (phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off') {
    const firstPoll = firstSample?.music_view_poll
    const finalPoll = finalSample?.music_view_poll
    if (!firstPoll || !finalPoll || finalPoll.timer_active ||
        finalPoll.refresh_calls !== firstPoll.refresh_calls ||
        finalPoll.native_messages_received - firstPoll.native_messages_received < samples.length * 5) {
      throw new Error(`MusicView native JSON pushes did not replace 1.5s binding polling: first=${JSON.stringify(firstPoll)} final=${JSON.stringify(finalPoll)}`)
    }
  } else if (phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-overlay-poll-off') {
    const firstPoll = firstSample?.music_view_poll
    const finalPoll = finalSample?.music_view_poll
    if (!firstPoll || !finalPoll || !finalPoll.timer_active ||
        finalPoll.refresh_calls - firstPoll.refresh_calls < samples.length * 3) {
      throw new Error(`MusicView 1.5s binding polling did not remain active: first=${JSON.stringify(firstPoll)} final=${JSON.stringify(finalPoll)}`)
    }
  }
  if (phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-main-poll-off') {
    const firstOverlay = firstSample?.overlay
    const finalOverlay = finalSample?.overlay
    if (!firstOverlay || !finalOverlay || !finalOverlay.timer_active ||
        finalOverlay.poll_calls_started - firstOverlay.poll_calls_started < samples.length * 4 ||
        finalOverlay.poll_calls_resolved + finalOverlay.poll_calls_rejected !== finalOverlay.poll_calls_started ||
        finalOverlay.poll_in_flight !== 0) {
      throw new Error(`Lyrics 100ms binding polling did not remain active: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
    }
  } else if (phaseMode === 'full-lyrics-overlay-main-global-poll-off') {
    const firstOverlay = firstSample?.overlay
    const finalOverlay = finalSample?.overlay
    if (!firstOverlay || !finalOverlay || finalOverlay.timer_active ||
        finalOverlay.poll_calls_started !== firstOverlay.poll_calls_started ||
        finalOverlay.poll_in_flight !== 0 ||
        finalOverlay.native_messages_received - firstOverlay.native_messages_received < samples.length * 5) {
      throw new Error(`Lyrics overlay native JSON push did not replace binding polling: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
    }
  } else if (phaseMode === 'full-lyrics-overlay-overlay-poll-off') {
    const firstOverlay = firstSample?.overlay
    const finalOverlay = finalSample?.overlay
    if (!firstOverlay || !finalOverlay || finalOverlay.timer_active ||
        finalOverlay.poll_calls_started !== firstOverlay.poll_calls_started ||
        finalOverlay.poll_in_flight !== 0) {
      throw new Error(`Lyrics 100ms binding polling was not isolated off: first=${JSON.stringify(firstOverlay)} final=${JSON.stringify(finalOverlay)}`)
    }
  }
  const overlayLast = samples.at(-1)?.overlay ?? null
  const nativeLyricsPushMode = phaseMode === 'full-lyrics-overlay-main-global-poll-off'
  if ((phaseMode === 'lyrics-overlay' || phaseMode === 'full-lyrics-overlay' || phaseMode === 'full-lyrics-overlay-poll-ab' || phaseMode === 'full-lyrics-overlay-poll-on' || phaseMode === 'full-lyrics-overlay-main-poll-off' || phaseMode === 'full-lyrics-overlay-main-global-poll-off' || phaseMode === 'full-lyrics-overlay-overlay-poll-off') &&
      (!overlayLast || overlayLast.poll_in_flight !== 0 ||
       (nativeLyricsPushMode ? overlayLast.native_messages_received < 10 :
        (phaseMode !== 'full-lyrics-overlay-poll-ab' && phaseMode !== 'full-lyrics-overlay-overlay-poll-off' && overlayLast.poll_calls_started < 10)))) {
    throw new Error(`Desktop lyrics overlay transport did not run cleanly: ${JSON.stringify(overlayLast)}`)
  }
  const go = samples.at(-1)?.go
  const nativeNoopMode = (go?.native_noop_messages ?? 0) > 0
  if (nativeNoopMode) {
    if (go.native_noop_messages !== last.native_messages_sent ||
        go.timeupdate_engine_entered !== 0 || go.timeupdate_engine_returned !== 0 || go.engine_in_flight !== 0) {
      throw new Error(`Native no-op messages and Go receive counters do not reconcile: renderer=${JSON.stringify(last)} go=${JSON.stringify(go)}`)
    }
  } else if (phaseMode === 'http-binding') {
    if (!go || go.timeupdate_binding_entered !== last.binding_calls_started + last.native_messages_sent ||
        go.timeupdate_binding_returned !== last.binding_calls_resolved + last.native_messages_sent ||
        go.timeupdate_engine_entered !== last.binding_calls_started + last.native_messages_sent ||
        go.timeupdate_engine_returned !== last.binding_calls_resolved + last.native_messages_sent ||
        go.engine_in_flight !== 0) {
      throw new Error(`HTTP binding calls and Go engine counters do not reconcile: renderer=${JSON.stringify(last)} go=${JSON.stringify(go)}`)
    }
  } else if (!go || go.timeupdate_binding_entered !== last.native_messages_sent ||
      go.timeupdate_binding_returned !== last.native_messages_sent ||
      go.timeupdate_engine_entered !== last.native_messages_sent ||
      go.timeupdate_engine_returned !== last.native_messages_sent || go.engine_in_flight !== 0) {
    throw new Error(`Native Renderer messages and Go engine counters do not reconcile: renderer=${JSON.stringify(last)} go=${JSON.stringify(go)}`)
  }
  if (go.binding_only_entered !== last.binding_only_calls_started ||
      go.binding_only_returned !== last.binding_only_calls_resolved + last.binding_only_calls_rejected) {
    throw new Error(`Renderer and Go same-signature binding-only counters do not reconcile: renderer=${JSON.stringify(last)} go=${JSON.stringify(go)}`)
  }

  // Verify the production transport's native WebView2 message channel separately
  // from the HTTP-binding memory phases above.
  await evaluate(`window.__myLiveHubMusicMemoryDiagnostics?.().stop_polling?.()`)
  let rawMessageBefore = null
  for (let attempt = 0; attempt < 10; attempt++) {
    rawMessageBefore = await evaluate(`window.__myLiveHubMusicMemoryDiagnosticsGo?.()`)
    if (rawMessageBefore && rawMessageBefore.binding_in_flight === 0 && rawMessageBefore.engine_in_flight === 0) break
    await wait(100)
  }
  if (!rawMessageBefore || rawMessageBefore.binding_in_flight !== 0 || rawMessageBefore.engine_in_flight !== 0) {
    throw new Error(`Could not drain pending HTMLAudio reports before native WebMessage smoke: ${JSON.stringify(rawMessageBefore)}`)
  }
  const nativeMessage = JSON.stringify({
    type: 'mylivehub:html-audio-timeupdate',
    session_id: 1,
    position_ms: 2468,
    duration_ms: 3600000,
  })
  await evaluate(`(() => {
    const webview = window.chrome?.webview
    if (!webview || typeof webview.postMessage !== 'function') throw new Error('WebView2 native postMessage API is unavailable')
    webview.postMessage(${JSON.stringify(nativeMessage)})
    return true
  })()`)
  let rawMessageAfter = null
  for (let attempt = 0; attempt < 10; attempt++) {
    await wait(50)
    rawMessageAfter = await evaluate(`window.__myLiveHubMusicMemoryDiagnosticsGo?.()`)
    if (rawMessageAfter?.timeupdate_engine_entered > rawMessageBefore.timeupdate_engine_entered) break
  }
  if (!rawMessageAfter ||
      rawMessageAfter.timeupdate_engine_entered !== rawMessageBefore.timeupdate_engine_entered + 1 ||
      rawMessageAfter.timeupdate_engine_returned !== rawMessageBefore.timeupdate_engine_returned + 1 ||
      rawMessageAfter.engine_in_flight !== 0) {
    throw new Error(`Native WebMessage did not reach the HTMLAudio Go engine exactly once: before=${JSON.stringify(rawMessageBefore)} after=${JSON.stringify(rawMessageAfter)}`)
  }

  let traceCompletion = null
  if (traceStarted) {
    await cdp('Tracing.end')
    traceCompletion = await Promise.race([traceComplete, wait(15000).then(() => null)])
    await fs.writeFile(outputPath + '.trace.json', JSON.stringify({
      started: true,
      completed: traceCompletion !== null,
      completion: traceCompletion,
      event_count: traceEvents.length,
      events: traceEvents,
    }, null, 2))
    if (!traceCompletion || traceEvents.length === 0) {
      throw new Error(`Chromium tracing did not deliver a complete event stream: completed=${traceCompletion !== null} events=${traceEvents.length}`)
    }
    const successfulMemoryDumps = phaseBoundaries.filter(boundary => boundary.native_memory_dump?.success === true).length
    if (successfulMemoryDumps === 0) {
      throw new Error('Chromium tracing completed but no Tracing.requestMemoryDump call succeeded')
    }
  } else {
    await fs.writeFile(outputPath + '.trace.json', JSON.stringify({
      started: false,
      start_error: traceStart.error || 'Tracing.start unsupported',
      event_count: 0,
    }, null, 2))
  }
  const mainPidMarkers = traceEvents.filter(item => JSON.stringify(item).includes('MYLIVEHUB_MAIN_RENDERER_PID_MARKER'))
  const lyricsPidMarkers = traceEvents.filter(item => JSON.stringify(item).includes('MYLIVEHUB_LYRICS_RENDERER_PID_MARKER'))
  const mainRendererPid = mainPidMarkers.map(item => Number(item.pid)).find(pid => Number.isInteger(pid) && pid > 0) ?? null
  const lyricsRendererPid = lyricsPidMarkers.map(item => Number(item.pid)).find(pid => Number.isInteger(pid) && pid > 0) ?? null
  const resourceDataSnapshots = traceEvents.flatMap(item => {
    if (item.name !== 'periodic_interval' || !String(item.cat || '').includes('memory-infra') || !Number.isInteger(Number(item.pid))) return []
    const allocators = item.args?.dumps?.allocators || {}
    const entry = Object.entries(allocators).find(([name]) => name.startsWith('blink_objects/blink_gc/main/blink::NetworkResourcesData::ResourceData'))
    if (!entry) return []
    const attrs = entry[1]?.attrs || {}
    const ownerEntry = Object.entries(allocators).find(([name]) => name.startsWith('blink_objects/blink_gc/main/blink::NetworkResourcesData ('))
    const parseHex = value => Number.parseInt(String(value ?? '0'), 16) || 0
    return [{ pid: Number(item.pid), timestamp: Number(item.ts) || 0, owner_object_count: parseHex(ownerEntry?.[1]?.attrs?.object_count?.value), object_count: parseHex(attrs.object_count?.value), allocated_bytes: parseHex(attrs.allocated_objects_size?.value) }]
  }).sort((a, b) => a.timestamp - b.timestamp)
  const resourceDataByPid = Object.fromEntries([...new Set(resourceDataSnapshots.map(item => item.pid))].map(pid => {
    const rows = resourceDataSnapshots.filter(item => item.pid === pid)
    const first = rows[0], last = rows.at(-1)
    return [String(pid), { first, last, delta_objects: last.object_count - first.object_count, delta_bytes: last.allocated_bytes - first.allocated_bytes }]
  }))
  const expectedRendererPids = rendererProcesses.filter(item => item.type === 'renderer').map(item => item.id)
  if (traceStarted) {
    for (const pid of expectedRendererPids) {
      const rows = resourceDataSnapshots.filter(item => item.pid === pid)
      if (rows.length < 2) throw new Error(`Missing NetworkResourcesData::ResourceData trace snapshots for Renderer PID ${pid}: ${JSON.stringify(rows)}`)
    }
  }
  const result = {
    target: { title: target.title, url: target.url, type: target.type },
    renderer_resource_data: { renderer_pids: expectedRendererPids, by_pid: resourceDataByPid, snapshots: resourceDataSnapshots },
    app_polling_diagnostics: phaseMode === 'full-lyrics-overlay-main-global-poll-off'
      ? { at_stop: appPollingAtStop, first: firstSample?.app_polling ?? null, last: finalSample?.app_polling ?? null }
      : null,
    chromium_processes: chromiumProcesses,
    renderer_processes: rendererProcesses,
    native_trace: { started: traceStarted, completed: traceCompletion !== null, event_count: traceEvents.length },
    native_web_message_smoke: {
      message_type: 'mylivehub:html-audio-timeupdate',
      before: rawMessageBefore,
      after: rawMessageAfter,
    },
    duration_seconds: durationSeconds,
    phase_a_seconds: phaseASeconds,
    phase_b_seconds: phaseBSeconds,
    phase_a2_seconds: phaseA2Seconds,
    phase_boundaries: phaseBoundaries,
    unsupported_cdp_methods: unsupported,
    sample_count: samples.length,
    elapsed_seconds: Math.round((Date.now() - startedAt) / 1000),
    first: validSamples[0],
    last: validSamples.at(-1),
    samples,
  }
  await fs.writeFile(outputPath, JSON.stringify(result, null, 2))
  process.stdout.write(`PASS: real Wails main Renderer; mode=${phaseMode}; duration=${phaseASeconds}s; local_ticks=${last.local_ticks}; native_messages=${last.native_messages_sent}; media clock ${last.audio_current_time.toFixed(1)}s\\n`)
} finally {
  ws.close()
  overlayWs?.close()
}
