import fs from 'node:fs'
import http from 'node:http'
import { Readable } from 'node:stream'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'

const require = createRequire(resolve(process.cwd(), 'package.json'))
const { chromium } = require('playwright')
const urlFile = process.env.MYLIVEHUB_PLAYBACK_URL_FILE
if (!urlFile || !fs.existsSync(urlFile)) throw new Error('real playback URL handoff file is missing')
const upstreamURL = fs.readFileSync(urlFile, 'utf8').trim()
if (!/^https?:\/\//i.test(upstreamURL)) throw new Error('handoff does not contain an HTTP(S) media URL')

const worklet = fs.readFileSync(resolve(process.cwd(), 'public/music-loudness-worklet.js'))
const server = http.createServer(async (request, response) => {
  response.setHeader('Access-Control-Allow-Origin', '*')
  response.setHeader('Access-Control-Allow-Methods', 'GET, HEAD, OPTIONS')
  response.setHeader('Access-Control-Allow-Headers', 'Range')
  response.setHeader('Access-Control-Expose-Headers', 'Accept-Ranges, Content-Range, Content-Length, Content-Type')
  if (request.method === 'OPTIONS') {
    response.writeHead(204).end()
    return
  }
  if (request.url === '/worklet.js') {
    response.setHeader('Content-Type', 'text/javascript; charset=utf-8')
    response.setHeader('Cache-Control', 'no-store')
    response.end(worklet)
    return
  }
  if (request.url !== '/media' || !['GET', 'HEAD'].includes(request.method ?? '')) {
    response.writeHead(404).end()
    return
  }
  try {
    const headers = {}
    if (request.headers.range) headers.Range = request.headers.range
    headers['User-Agent'] = 'My-LiveHub playback memory soak'
    const upstream = await fetch(upstreamURL, { method: request.method, headers, redirect: 'follow' })
    const forwarded = ['accept-ranges', 'content-range', 'content-length', 'content-type', 'etag', 'last-modified']
    for (const name of forwarded) {
      const value = upstream.headers.get(name)
      if (value) response.setHeader(name, value)
    }
    response.setHeader('Cache-Control', 'no-store')
    response.writeHead(upstream.status)
    if (request.method === 'HEAD' || !upstream.body) {
      response.end()
      return
    }
    Readable.fromWeb(upstream.body).pipe(response)
  } catch (error) {
    response.writeHead(502).end(String(error))
  }
})
await new Promise((resolveListen, reject) => {
  server.once('error', reject)
  server.listen(0, '127.0.0.1', resolveListen)
})
const address = server.address()
if (!address || typeof address === 'string') throw new Error('memory soak media proxy did not bind')

const browser = await chromium.launch({
  headless: true,
  args: ['--autoplay-policy=no-user-gesture-required', '--ignore-certificate-errors'],
})
const results = []
try {
  for (const mode of ['native', 'web-audio', 'web-audio-with-bridge']) {
    const page = await browser.newPage()
    const session = await page.context().newCDPSession(page)
    await session.send('HeapProfiler.enable')
    await session.send('Performance.enable')
    await page.goto('http://127.0.0.1:' + address.port + '/')
    const setup = await page.evaluate(async ({ mode, port }) => {
      const audio = new Audio()
      audio.crossOrigin = 'anonymous'
      audio.preload = 'none'
      audio.src = 'http://127.0.0.1:' + port + '/media'
      let context = null
      let source = null
      let worklet = null
      let gain = null
      if (mode !== 'native') {
        context = new AudioContext({ latencyHint: 'playback' })
        await context.resume()
        await context.audioWorklet.addModule('/worklet.js')
        source = context.createMediaElementSource(audio)
        worklet = new AudioWorkletNode(context, 'mylivehub-loudness-normalizer', {
          numberOfInputs: 1,
          numberOfOutputs: 1,
          channelCount: 2,
          channelCountMode: 'explicit',
          outputChannelCount: [2],
        })
        gain = context.createGain()
        source.connect(worklet).connect(gain).connect(context.destination)
        audio.volume = 1
      }
      let bridgeCalls = 0
      let bridgeInFlight = false
      let bridgeTimer = 0
      if (mode === 'web-audio-with-bridge') {
        bridgeTimer = window.setInterval(() => {
          if (audio.paused || audio.ended || bridgeInFlight) return
          bridgeInFlight = true
          bridgeCalls++
          Promise.resolve().then(() => ({
            position: Math.round(audio.currentTime * 1000),
            duration: Math.round((audio.duration || 0) * 1000),
          })).finally(() => { bridgeInFlight = false })
        }, 100)
      }
      await audio.play()
      window.__soak = { audio, context, source, worklet, gain, bridgeTimer, getBridgeCalls: () => bridgeCalls }
      return { mode, playing: !audio.paused, crossOrigin: audio.crossOrigin }
    }, { mode, port: address.port })
    if (!setup.playing) throw new Error(mode + ' failed to start playback')

    const samples = []
    const startedAt = Date.now()
    for (let second = 0; second <= 90; second += 15) {
      const wait = startedAt + second * 1000 - Date.now()
      if (wait > 0) await page.waitForTimeout(wait)
      await session.send('HeapProfiler.collectGarbage')
      const heap = await session.send('HeapProfiler.getHeapUsage')
      const dom = await session.send('Memory.getDOMCounters')
      const state = await page.evaluate(() => ({
        currentTime: window.__soak.audio.currentTime,
        duration: window.__soak.audio.duration,
        paused: window.__soak.audio.paused,
        readyState: window.__soak.audio.readyState,
        bridgeCalls: window.__soak.getBridgeCalls(),
        audioContextState: window.__soak.context?.state ?? 'native',
      }))
      samples.push({
        elapsedSeconds: second,
        jsHeapUsedMB: Number((heap.usedSize / 1048576).toFixed(2)),
        jsHeapTotalMB: Number((heap.totalSize / 1048576).toFixed(2)),
        domNodes: dom.nodes,
        jsEventListeners: dom.jsEventListeners,
        ...state,
      })
      if (state.paused || state.currentTime <= 0) throw new Error(mode + ' stopped unexpectedly: ' + JSON.stringify(state))
    }

    await page.evaluate(async () => {
      const item = window.__soak
      if (item.bridgeTimer) clearInterval(item.bridgeTimer)
      item.audio.pause()
      item.audio.removeAttribute('src')
      item.audio.load()
      try { item.source?.disconnect() } catch {}
      try { item.worklet?.disconnect() } catch {}
      try { item.gain?.disconnect() } catch {}
      if (item.context && item.context.state !== 'closed') await item.context.close()
    })
    await session.send('HeapProfiler.collectGarbage')
    const afterStop = await session.send('HeapProfiler.getHeapUsage')
    results.push({
      mode,
      samples,
      afterStopJsHeapUsedMB: Number((afterStop.usedSize / 1048576).toFixed(2)),
      bridgeCalls: samples.at(-1)?.bridgeCalls ?? 0,
    })
    await page.close()
  }
  console.log('MUSIC_PLAYBACK_MEMORY_SOAK', JSON.stringify({
    durationSecondsPerMode: 90,
    modes: results,
    note: 'JS heap is sampled after forced GC. Native Chromium media/GPU allocations are not represented by JS heap; compare these results with Windows process Private Bytes in the user reproduction.',
  }))
} finally {
  await browser.close()
  await new Promise(resolveClose => server.close(resolveClose))
}
