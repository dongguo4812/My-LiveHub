import fs from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'

// Resolve from app/frontend, where the workflow installs Playwright.
const require = createRequire(resolve(process.cwd(), 'package.json'))
const { chromium } = require('playwright')

const urlFile = process.env.MYLIVEHUB_PLAYBACK_URL_FILE
if (!urlFile || !fs.existsSync(urlFile)) throw new Error('real playback URL handoff file is missing')
const mediaURL = fs.readFileSync(urlFile, 'utf8').trim()
if (!/^https?:\/\//i.test(mediaURL)) throw new Error('handoff does not contain an HTTP(S) media URL')

const browser = await chromium.launch({
  headless: true,
  args: ['--autoplay-policy=no-user-gesture-required', '--ignore-certificate-errors'],
})
try {
  const page = await browser.newPage({ ignoreHTTPSErrors: true })
  page.on('pageerror', error => console.error('browser page error:', error.message))

  // WebMediaPlayerImpl exposes native audio, DataSource and Demuxer memory
  // through Chromium's memory-infra dump providers.
  const mediaSession = await page.context().newCDPSession(page)
  const tracingSession = await browser.newBrowserCDPSession()
  const mediaPlayerProperties = new Map()
  const mediaPlayerEvents = new Map()
  mediaSession.on('Media.playerCreated', event => {
    mediaPlayerEvents.set(event.player.playerId, { created: true, destroyed: false })
  })
  mediaSession.on('Media.playerPropertiesChanged', event => {
    const properties = mediaPlayerProperties.get(event.playerId) ?? {}
    for (const property of event.properties ?? []) properties[property.name] = property.value
    mediaPlayerProperties.set(event.playerId, properties)
  })
  mediaSession.on('Media.playerEventsAdded', event => {
    for (const item of event.events ?? []) {
      let payload
      try { payload = JSON.parse(item.value ?? '{}') } catch { continue }
      if (payload.event === 'kWebMediaPlayerDestroyed') {
        const state = mediaPlayerEvents.get(event.playerId) ?? { created: false, destroyed: false }
        state.destroyed = true
        mediaPlayerEvents.set(event.playerId, state)
      }
    }
  })
  await mediaSession.send('Media.enable')

  async function captureMediaMemory(label) {
    const tracingComplete = new Promise(resolve => {
      const handler = event => {
        tracingSession.off('Tracing.tracingComplete', handler)
        resolve(event)
      }
      tracingSession.on('Tracing.tracingComplete', handler)
    })
    await tracingSession.send('Tracing.start', {
      categories: 'disabled-by-default-memory-infra',
      transferMode: 'ReturnAsStream',
    })
    const requested = await tracingSession.send('Tracing.requestMemoryDump', {
      deterministic: true,
      levelOfDetail: 'detailed',
    })
    if (!requested.success) throw new Error('Chromium memory dump request failed: ' + label)
    await tracingSession.send('Tracing.end')
    const completed = await tracingComplete
    const chunks = []
    const stream = completed.stream
    if (!stream) throw new Error('Chromium memory dump stream is missing: ' + label)
    while (true) {
      const chunk = await tracingSession.send('IO.read', { handle: stream, size: 4 * 1024 * 1024 })
      chunks.push(chunk.base64Encoded ? Buffer.from(chunk.data, 'base64').toString('utf8') : chunk.data)
      if (chunk.eof) break
    }
    await tracingSession.send('IO.close', { handle: stream }).catch(() => {})
    const trace = JSON.parse(chunks.join(''))
    const players = []
    for (const event of trace.traceEvents ?? []) {
      const allocators = event.args?.dumps?.allocators
      if (!allocators) continue
      for (const [root, rootDump] of Object.entries(allocators)) {
        const match = root.match(/^media\/webmediaplayer\/(player_0x[0-9a-f]+)$/i)
        if (!match) continue
        const playerId = match[1]
        const readBytes = component => {
          const value = allocators[`media/webmediaplayer/${component}/${playerId}`]?.attrs?.size?.value
          return value ? Number.parseInt(value, 16) : 0
        }
        const totalValue = allocators['media/webmediaplayer']?.attrs?.size?.value
        players.push({
          rendererPid: event.pid,
          playerId,
          state: rootDump.attrs?.player_state?.value ?? '',
          totalBytes: totalValue ? Number.parseInt(totalValue, 16) : 0,
          audioBytes: readBytes('audio'),
          dataSourceBytes: readBytes('data_source'),
          demuxerBytes: readBytes('demuxer'),
        })
      }
    }
    return {
      label,
      dumpGuid: requested.dumpGuid,
      chromiumVersion: browser.version(),
      players,
      playerProperties: [...mediaPlayerProperties.values()],
    }
  }
  await page.setContent(`
    <!doctype html><html><body>
      <button id="start">Start real media playback</button>
      <audio id="audio" preload="auto"></audio>
      <output id="state">idle</output>
      <script>
        const audio = document.querySelector('#audio')
        const state = document.querySelector('#state')
        for (const name of ['loadstart','loadedmetadata','canplay','playing','pause','timeupdate','ended','error','stalled','waiting']) {
          audio.addEventListener(name, () => { state.value = name })
        }
        document.querySelector('#start').addEventListener('click', async () => {
          try { await audio.play(); state.value = 'play-promise-resolved' }
          catch (error) { state.value = 'play-rejected:' + error.name + ':' + error.message }
        })
        window.testAudio = audio
      </script>
    </body></html>
  `)
  await page.locator('#audio').evaluate((audio, src) => {
    audio.src = src
    // Mirror a seek command arriving before loadedmetadata. The browser must
    // queue this position instead of silently dropping it.
    audio.currentTime = 1
    audio.load()
  }, mediaURL)
  await page.waitForFunction(() => window.testAudio?.readyState >= 1, null, { timeout: 60000 })
  const queuedSeek = await page.evaluate(() => ({ currentTime: window.testAudio.currentTime, duration: window.testAudio.duration }))
  if (Math.abs(queuedSeek.currentTime - 1) > 0.75) {
    throw new Error('HTMLAudio discarded a seek issued before metadata: ' + JSON.stringify(queuedSeek))
  }
  await page.locator('#start').click()
  await page.waitForFunction(() => {
    const audio = window.testAudio
    return audio && !audio.paused && audio.readyState >= 2 && audio.currentTime > 0
  }, null, { timeout: 60000 })
  const started = await page.evaluate(() => ({
    paused: window.testAudio.paused,
    readyState: window.testAudio.readyState,
    currentTime: window.testAudio.currentTime,
    duration: window.testAudio.duration,
    networkState: window.testAudio.networkState,
    errorCode: window.testAudio.error?.code ?? 0,
  }))
  if (started.paused || started.currentTime <= 0 || started.readyState < 2) {
    throw new Error('HTMLAudio did not enter active playback: ' + JSON.stringify(started))
  }

  await page.waitForTimeout(500)
  const mediaMemoryDuringPlayback1 = await captureMediaMemory('playing-0')
  await page.waitForTimeout(15_000)
  const mediaMemoryDuringPlayback2 = await captureMediaMemory('playing-15s')
  await page.waitForTimeout(15_000)
  const mediaMemoryDuringPlayback3 = await captureMediaMemory('playing-30s')
  if ([mediaMemoryDuringPlayback1, mediaMemoryDuringPlayback2, mediaMemoryDuringPlayback3]
    .some(sample => sample.players.length === 0)) {
    throw new Error('Chromium did not expose active WebMediaPlayer memory allocations')
  }
  if (![...mediaPlayerProperties.values()].some(properties => properties.kAudioDecoderName)) {
    throw new Error('Chromium did not report the active audio decoder name')
  }

  await page.evaluate(() => window.testAudio.pause())
  await page.waitForFunction(() => window.testAudio.paused)
  const seekTarget = await page.evaluate(() => {
    const audio = window.testAudio
    if (!Number.isFinite(audio.duration) || audio.duration <= 2) {
      throw new Error('media duration is too short to verify seeking')
    }
    audio.currentTime = 1
    return 1
  })
  await page.waitForFunction(target => Math.abs(window.testAudio.currentTime - target) < 0.75, seekTarget, { timeout: 15000 })
  const seekResult = await page.evaluate(target => ({
    requested: target,
    actual: window.testAudio.currentTime,
    duration: window.testAudio.duration,
  }), seekTarget)
  if (Math.abs(seekResult.actual - seekResult.requested) > 0.75) {
    throw new Error('HTMLAudio seek did not reach requested position: ' + JSON.stringify(seekResult))
  }
  await page.evaluate(() => { window.testAudio.volume = 0.35 })
  await page.evaluate(async () => { await window.testAudio.play() })
  await page.waitForFunction(() => !window.testAudio.paused && window.testAudio.currentTime > 0.1, null, { timeout: 30000 })
  const resumed = await page.evaluate(() => ({
    paused: window.testAudio.paused,
    currentTime: window.testAudio.currentTime,
    volume: window.testAudio.volume,
    readyState: window.testAudio.readyState,
  }))
  if (resumed.paused || resumed.volume !== 0.35) {
    throw new Error('HTMLAudio pause/resume/volume smoke test failed: ' + JSON.stringify(resumed))
  }
  await page.evaluate(() => { window.testAudio.pause(); window.testAudio.removeAttribute('src'); window.testAudio.load() })
  const stopped = await page.evaluate(() => ({
    paused: window.testAudio.paused,
    sourceAttribute: window.testAudio.getAttribute('src'),
    readyState: window.testAudio.readyState,
  }))
  // HTMLMediaElement.currentSrc is allowed to retain the last selected URL after
  // removeAttribute('src') + load(); the observable stop contract is no source
  // attribute, paused playback, and HAVE_NOTHING (readyState === 0).
  if (!stopped.paused || stopped.sourceAttribute !== null || stopped.readyState !== 0) {
    throw new Error('HTMLAudio stop did not release playback: ' + JSON.stringify(stopped))
  }
  await mediaSession.send('HeapProfiler.collectGarbage')
  await page.waitForTimeout(500)
  const mediaMemoryAfterStop = await captureMediaMemory('stopped')
  if (mediaMemoryAfterStop.players.length !== 0) {
    throw new Error('WebMediaPlayer native memory allocations remained after stop: ' + JSON.stringify(mediaMemoryAfterStop.players))
  }
  const mediaPlayerSummary = {
    created: mediaPlayerEvents.size,
    destroyed: [...mediaPlayerEvents.values()].filter(player => player.destroyed).length,
    decoder: [...mediaPlayerProperties.values()].map(properties => ({
      name: properties.kAudioDecoderName ?? '',
      renderer: properties.kRendererName ?? '',
      platformDecoder: properties.kIsPlatformAudioDecoder ?? '',
      frameUrl: properties.kFrameUrl ?? '',
      frameTitle: properties.kFrameTitle ?? '',
    })),
  }
  console.log('REAL_HTMLAUDIO_PLAYBACK_PASS', JSON.stringify({
    started, resumed, seekResult, stopped, mediaPlayerSummary,
    mediaMemoryDuringPlayback1, mediaMemoryDuringPlayback2, mediaMemoryDuringPlayback3, mediaMemoryAfterStop,
  }))
} finally {
  await browser.close()
}
