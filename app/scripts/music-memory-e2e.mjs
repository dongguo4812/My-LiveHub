import { spawn } from 'node:child_process'
import { readFile, mkdir, writeFile } from 'node:fs/promises'
import path from 'node:path'
import process from 'node:process'

const appRoot = process.cwd()
const exe = path.join(appRoot, 'bin', 'My-LiveHub.exe')
const artifactDir = path.join(appRoot, 'artifacts', 'music-memory-e2e')
const sampler = path.join(appRoot, 'scripts', 'music-memory-process-sampler.ps1')
const scriptPath = path.resolve(appRoot, '..', 'lx-js', 'fish  music 1.10.05.js')
const resultPath = path.join(artifactDir, 'result.json')
const goSamplesPath = path.join(artifactDir, 'go-memory-samples.jsonl')
const processCSV = path.join(artifactDir, 'process-memory.csv')
const durationMs = 10 * 60 * 1000
const pollMs = 2000

await mkdir(artifactDir, { recursive: true })
const source = await readFile(scriptPath, 'utf8')
const app = spawn(exe, [], {
  cwd: appRoot,
  windowsHide: false,
  env: {
    ...process.env,
    MYLIVEHUB_MEMORY_DIAGNOSTICS: '1',
  },
  stdio: 'ignore',
})
let socket
let commandID = 0
const pending = new Map()
const recentTracks = []
let loopCount = 0
let transitionCount = 0
let previousTrackID = ''
let firstTrackID = ''
let secondTrackID = ''
let goSampleCount = 0
let samplerProcess

function delay(ms) { return new Promise(resolve => setTimeout(resolve, ms)) }
async function waitFor(fn, timeoutMs, label) {
  const end = Date.now() + timeoutMs
  let lastError
  while (Date.now() < end) {
    try {
      const value = await fn()
      if (value) return value
    } catch (error) { lastError = error }
    await delay(500)
  }
  throw new Error(`Timed out waiting for ${label}${lastError ? `: ${lastError}` : ''}`)
}
async function connectCDP() {
  const version = await waitFor(async () => {
    const response = await fetch('http://127.0.0.1:9222/json/version')
    if (!response.ok) return null
    return response.json()
  }, 90000, 'WebView2 DevTools endpoint')
  const targets = await waitFor(async () => {
    const response = await fetch('http://127.0.0.1:9222/json/list')
    if (!response.ok) return null
    const list = await response.json()
    return list.find(item => item.type === 'page' && item.webSocketDebuggerUrl)
  }, 30000, 'main WebView2 page')
  socket = new WebSocket(targets.webSocketDebuggerUrl)
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true })
    socket.addEventListener('error', reject, { once: true })
  })
  socket.addEventListener('message', event => {
    let message
    try { message = JSON.parse(String(event.data)) } catch { return }
    if (message.id && pending.has(message.id)) {
      const entry = pending.get(message.id)
      pending.delete(message.id)
      if (message.error) entry.reject(new Error(message.error.message))
      else entry.resolve(message.result)
    }
  })
  return version
}
function cdp(method, params = {}) {
  const id = ++commandID
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject })
    socket.send(JSON.stringify({ id, method, params }))
  })
}
async function evaluate(expression) {
  const result = await cdp('Runtime.evaluate', {
    expression,
    awaitPromise: true,
    returnByValue: true,
    userGesture: true,
  })
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text)
  if (result.result?.subtype === 'error') throw new Error(result.result.description)
  return result.result?.value
}
async function getSnapshot() {
  return evaluate('window.__myLiveHubMusicMemoryE2E.snapshot()')
}
try {
  if (app.pid == null) throw new Error('failed to launch My-LiveHub')
  const devtools = await connectCDP()
  await waitFor(async () => evaluate(`(() => {
    const button = [...document.querySelectorAll('button.nav-item')].find(item => item.innerText.includes('音乐播放'))
    if (button) { button.click(); return true }
    return false
  })()`), 60000, 'music navigation button')
  await waitFor(async () => evaluate(`typeof window.__myLiveHubMusicMemoryE2E?.run === 'function'`), 60000, 'music E2E bridge')
  const setup = await evaluate(`window.__myLiveHubMusicMemoryE2E.run(${JSON.stringify(source)})`)
  if (!setup || setup.mode !== 'loop' || setup.tracks?.length !== 2) throw new Error(`playlist setup did not verify: ${JSON.stringify(setup)}`)
  firstTrackID = setup.tracks[0].id
  secondTrackID = setup.tracks[1].id
  console.log('REAL_PLAYLIST_READY', JSON.stringify(setup))

  await waitFor(async () => {
    const diag = await evaluate('window.__myLiveHubMusicMemoryDiagnostics()')
    return diag && !diag.audio_paused && diag.audio_ready_state >= 2
  }, 120000, 'real HTMLAudio playback')
  const playbackRate = await evaluate('window.__myLiveHubMusicMemoryDiagnostics().set_playback_rate(16)')
  if (playbackRate !== 16) throw new Error(`failed to apply 16x accelerated playback: ${playbackRate}`)
  let previousPosition = 0
  await waitFor(async () => {
    const diag = await evaluate('window.__myLiveHubMusicMemoryDiagnostics()')
    const moving = !diag.audio_paused && diag.audio_current_time > previousPosition + 0.05
    previousPosition = diag.audio_current_time
    return moving
  }, 30000, 'advancing HTMLAudio media clock')
  console.log('REAL_HTMLAUDIO_PLAYING', JSON.stringify({ playback_rate: playbackRate, initial_position: previousPosition }))

  samplerProcess = spawn('pwsh', [
    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', sampler,
    '-RootPid', String(app.pid),
    '-DurationSeconds', '600',
    '-IntervalSeconds', '5',
    '-OutputPath', processCSV,
  ], { cwd: appRoot, windowsHide: true, stdio: 'ignore' })

  const startedAt = Date.now()
  const deadline = startedAt + durationMs
  let lastGoSampleAt = 0
  let lastConfirmedPlayingAt = startedAt
  while (Date.now() < deadline) {
    if (app.exitCode !== null) throw new Error(`My-LiveHub exited during playback stress test: code=${app.exitCode}`)
    const snapshot = await getSnapshot()
    if (!snapshot || !snapshot.playlist_active || snapshot.playlist_mode !== 'loop') {
      throw new Error(`playlist stopped or left loop mode during stress test: ${JSON.stringify(snapshot)}`)
    }
    if (snapshot.playback_state === 'playing') {
      const liveAudio = await evaluate('window.__myLiveHubMusicMemoryDiagnostics()')
      if (!liveAudio.audio_paused) lastConfirmedPlayingAt = Date.now()
    }
    if (Date.now() - lastConfirmedPlayingAt > 45000) {
      throw new Error(`HTMLAudio did not resume after a track transition within 45 seconds: ${JSON.stringify(snapshot)}`)
    }
    if (snapshot.track_id && snapshot.track_id !== previousTrackID) {
      if (previousTrackID) {
        transitionCount++
        if (previousTrackID === secondTrackID && snapshot.track_id === firstTrackID) loopCount++
      }
      previousTrackID = snapshot.track_id
      recentTracks.push({ at_ms: Date.now() - startedAt, id: snapshot.track_id, title: snapshot.track_title })
      if (recentTracks.length > 200) recentTracks.shift()
    }
    if (Date.now() - lastGoSampleAt >= 30000) {
      const go = await evaluate('window.__myLiveHubMusicMemoryDiagnosticsGo()')
      await writeFile(goSamplesPath, JSON.stringify({ at: new Date().toISOString(), elapsed_ms: Date.now() - startedAt, playback: snapshot, go }) + '\n', { flag: 'a' })
      goSampleCount++
      lastGoSampleAt = Date.now()
    }
    await delay(pollMs)
  }
  const samplerDeadline = Date.now() + 15000
  while (samplerProcess && samplerProcess.exitCode === null && Date.now() < samplerDeadline) await delay(250)
  const finalSnapshot = await getSnapshot()
  const finalDiag = await evaluate('window.__myLiveHubMusicMemoryDiagnostics()')
  const result = {
    outcome: 'passed',
    duration_ms: Date.now() - startedAt,
    acceleration: '16x real HTMLAudio playback',
    simulated_media_hours: (Date.now() - startedAt) * 16 / 3600000,
    playlist: setup,
    transitions: transitionCount,
    loop_count: loopCount,
    go_memory_samples: goSampleCount,
    final_snapshot: finalSnapshot,
    final_html_audio: finalDiag,
    recent_tracks: recentTracks,
    process_memory_csv: processCSV,
    process_sampler_exit_code: samplerProcess.exitCode,
    devtools: { browser: devtools.Browser, user_agent: devtools['User-Agent'] },
  }
  if (transitionCount < 2 || loopCount < 1) throw new Error(`insufficient real ended->next->loop transitions: ${JSON.stringify(result)}`)
  if (finalDiag.audio_paused || finalSnapshot.playback_state !== 'playing') throw new Error('HTMLAudio was not still playing at the end of the 10-minute sample')
  await writeFile(resultPath, JSON.stringify(result, null, 2))
  console.log('MUSIC_MEMORY_E2E_RESULT', JSON.stringify(result))
} catch (error) {
  const failure = { outcome: 'failed', error: error instanceof Error ? error.stack || error.message : String(error), app_pid: app.pid, transitions: transitionCount, loop_count: loopCount }
  await writeFile(resultPath, JSON.stringify(failure, null, 2)).catch(() => {})
  console.error('MUSIC_MEMORY_E2E_FAILED', failure.error)
  process.exitCode = 1
} finally {
  try { socket?.close() } catch {}
  if (samplerProcess && samplerProcess.exitCode === null) samplerProcess.kill()
  if (app.exitCode === null) {
    app.kill()
    await Promise.race([new Promise(resolve => app.once('exit', resolve)), delay(10000)])
  }
}
