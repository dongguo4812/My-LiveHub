const port = Number(process.argv[2] || 9222)
const phaseASeconds = Number(process.argv[3] || 120)
const legacyInvocation = Boolean(process.argv[4] && !/^\d+$/.test(process.argv[4]))
const phaseBSeconds = legacyInvocation ? 0 : Number(process.argv[4] || 0)
const outputPath = legacyInvocation ? process.argv[4] : process.argv[5]
if (!outputPath) throw new Error('output path is required')
const durationSeconds = phaseASeconds + phaseBSeconds
const fs = await import('node:fs/promises')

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
let nextId = 0
const pending = new Map()
ws.addEventListener('message', event => {
  const message = JSON.parse(event.data)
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
  try {
    const processInfo = await browserCdp('SystemInfo.getProcessInfo')
    rendererProcesses = (processInfo.processInfo || []).filter(item => item.type === 'renderer')
  } finally { browserWs.close() }
  if (rendererProcesses.length === 0) throw new Error('CDP browser endpoint did not report a Chromium Renderer PID')
  await fs.writeFile(outputPath + '.pids.json', JSON.stringify(rendererProcesses, null, 2))
  const samples = []
  const startedAt = Date.now()
  const phaseAEndsAt = startedAt + phaseASeconds * 1000
  const endAt = phaseAEndsAt + phaseBSeconds * 1000
  let pollingStopped = false
  while (Date.now() <= endAt) {
    if (!pollingStopped && phaseBSeconds > 0 && Date.now() >= phaseAEndsAt) {
      await evaluate(`window.__myLiveHubMusicMemoryDiagnostics?.().stop_polling(); true`)
      pollingStopped = true
    }
    const raw = await evaluate(`Promise.resolve(window.__myLiveHubMusicMemoryDiagnosticsGo?.()).then(go => JSON.stringify({ phase: ${pollingStopped ? "'B'" : "'A'"}, diagnostics: window.__myLiveHubMusicMemoryDiagnostics?.() ?? null, go, heap_used: performance.memory?.usedJSHeapSize ?? null, heap_total: performance.memory?.totalJSHeapSize ?? null, timestamp: Date.now() }))`)
    const sample = JSON.parse(raw)
    samples.push(sample)
    process.stdout.write(JSON.stringify(sample) + '\\n')
    await wait(Math.min(10000, Math.max(0, endAt - Date.now())))
  }
  const last = samples.at(-1)?.diagnostics
  if (!last) throw new Error('Production htmlAudio.ts diagnostic hook is absent in the Wails main Renderer')
  if (!last.start_requested || !last.start_completed || last.start_error) {
    throw new Error(`Production Renderer did not complete the Go diagnostic playback command: ${JSON.stringify(last)}`)
  }
  if (last.audio_paused || last.audio_current_time < 5 || last.audio_ready_state < 2) {
    throw new Error(`Production HTMLAudio is not audibly progressing: ${JSON.stringify(last)}`)
  }
  if (last.binding_calls_started < 10 || last.binding_calls_resolved + last.binding_calls_rejected !== last.binding_calls_started) {
    throw new Error(`Wails binding calls do not reconcile: ${JSON.stringify(last)}`)
  }
  if (last.binding_in_flight_current !== 0) throw new Error(`Wails binding request remains in flight at test end: ${JSON.stringify(last)}`)
  if (last.report_attempts !== last.binding_calls_started) throw new Error(`timeupdate report/binding start mismatch: ${JSON.stringify(last)}`)
  if (phaseBSeconds > 0) {
    const phaseA = samples.filter(sample => sample.phase === 'A')
    const phaseB = samples.filter(sample => sample.phase === 'B')
    if (phaseA.length < 2 || phaseB.length < 2) throw new Error('A/B soak did not collect enough samples for both phases')
    if (phaseB.at(-1).diagnostics.timer_ticks !== phaseB[0].diagnostics.timer_ticks ||
        phaseB.at(-1).diagnostics.report_attempts !== phaseB[0].diagnostics.report_attempts) {
      throw new Error('The real 100ms polling interval continued during the disabled phase')
    }
    if (phaseB.at(-1).diagnostics.audio_current_time - phaseB[0].diagnostics.audio_current_time < phaseBSeconds * 0.8) {
      throw new Error('Audio playback did not continue while the 100ms interval was disabled')
    }
  }
  const go = samples.at(-1)?.go
  if (!go || go.timeupdate_binding_entered !== last.binding_calls_started ||
      go.timeupdate_binding_returned !== last.binding_calls_resolved + last.binding_calls_rejected) {
    throw new Error(`Renderer and Go timeupdate binding counters do not reconcile: renderer=${JSON.stringify(last)} go=${JSON.stringify(go)}`)
  }
  if (go.timeupdate_engine_entered !== go.timeupdate_binding_entered ||
      go.timeupdate_engine_returned !== go.timeupdate_binding_returned ||
      go.engine_in_flight !== 0) {
    throw new Error(`Go timeupdate binding and engine counters do not reconcile: ${JSON.stringify(go)}`)
  }
  const result = {
    target: { title: target.title, url: target.url, type: target.type },
    renderer_processes: rendererProcesses,
    duration_seconds: durationSeconds,
    phase_a_seconds: phaseASeconds,
    phase_b_seconds: phaseBSeconds,
    sample_count: samples.length,
    elapsed_seconds: Math.round((Date.now() - startedAt) / 1000),
    first: samples[0],
    last: samples.at(-1),
    samples,
  }
  await fs.writeFile(outputPath, JSON.stringify(result, null, 2))
  process.stdout.write(`PASS: real Wails main Renderer; A=${phaseASeconds}s B=${phaseBSeconds}s; ${last.binding_calls_started} real timeupdate binding calls; media clock ${last.audio_current_time.toFixed(1)}s\\n`)
} finally {
  ws.close()
}
