import fs from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'

const require = createRequire(resolve(process.cwd(), 'package.json'))
const { chromium } = require('playwright')
const ts = require('typescript')
const source = fs.readFileSync(resolve(process.cwd(), 'src/services/htmlAudio.ts'), 'utf8')
  .replace(/^import .*;?\r?\n/gm, '')
  .replace(/^export\s+/gm, '')
const compiled = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.None },
}).outputText

const browser = await chromium.launch({ headless: true })
const assert = (ok, message) => { if (!ok) throw new Error(message) }

async function harness() {
  const page = await browser.newPage()
  await page.setContent('<!doctype html><html><body></body></html>')
  const prelude = String.raw\`
    const Events = { On(_name, callback) {
      window.__handler = callback
      return () => { window.__unsubscribed = true; window.__handler = null }
    } }
    const MusicService = { ReportHTMLAudioEvent: async () => {} }
    class FakeAudio {
      constructor() {
        this.listeners = new Map(); this.attributes = new Map()
        this.paused = true; this.ended = false; this.volume = 1
        this.currentTime = 0; this.duration = 180
        window.__elements.push(this)
      }
      addEventListener(t, f) {
        if (!this.listeners.has(t)) this.listeners.set(t, new Set())
        this.listeners.get(t).add(f)
      }
      removeEventListener(t, f) { this.listeners.get(t)?.delete(f) }
      listenerCount() { return [...this.listeners.values()].reduce((n, s) => n + s.size, 0) }
      pause() { this.paused = true }
      play() { this.paused = false; return Promise.resolve() }
      removeAttribute(n) { this.attributes.delete(n); if (n === 'src') this._src = '' }
      getAttribute(n) { return this.attributes.get(n) ?? null }
      set src(v) { this._src = v; this.attributes.set('src', v) }
      get src() { return this._src || '' }
      load() {}
    }
    class FakeNode {
      constructor() { this.disconnectCalls = 0; this.gain = { value: 1 }; this.port = { postMessage() {}, close() {} } }
      connect() {}
      disconnect() { this.disconnectCalls++ }
    }
    class FakeAudioContext {
      constructor() {
        this.state = 'running'; this.destination = {}; this.closeCalls = 0
        this.sources = []; this.gains = []
        this.audioWorklet = { addModule: async () => {
          if (window.__failWorkletModule) throw new Error('injected addModule failure')
        } }
        window.__contexts.push(this)
      }
      resume() {
        if (window.__rejectResumeOnce) {
          window.__rejectResumeOnce = false
          return Promise.reject(new Error('injected resume rejection'))
        }
        return Promise.resolve()
      }
      close() { this.closeCalls++; this.state = 'closed'; return Promise.resolve() }
      createMediaElementSource() { const n = new FakeNode(); this.sources.push(n); return n }
      createGain() {
        if (window.__failGainAt && this.gains.length + 1 === window.__failGainAt) throw new Error('injected createGain failure')
        const n = new FakeNode(); this.gains.push(n); return n
      }
    }
    class FakeAudioWorkletNode extends FakeNode {
      constructor() { super(); if (window.__failWorkletNode) throw new Error('injected AudioWorkletNode failure') }
    }
    window.__elements = []; window.__contexts = []
    window.__rejectResumeOnce = false; window.__failWorkletModule = false
    window.__failWorkletNode = false; window.__failGainAt = 0
    window.Audio = FakeAudio; window.AudioContext = FakeAudioContext
    window.AudioWorkletNode = FakeAudioWorkletNode
  \`
  const postlude = String.raw\`
    window.__api = {
      switchAudioMode, enqueueAudioCommand, disposeHTMLAudioForShutdown,
      audio: () => audio, pending: () => pendingCommands.length,
      maximum: () => MAX_PENDING_AUDIO_COMMANDS,
    }
  \`
  await page.addScriptTag({ content: prelude + compiled + postlude })
  return page
}

try {
  const page = await harness()

  // Resume failure must fall back inside the current transition, not deadlock
  // by enqueuing a second transition behind itself.
  const resume = await page.evaluate(async () => {
    const api = window.__api
    await api.switchAudioMode(true)
    const context = window.__contexts[0]
    context.state = 'suspended'
    window.__rejectResumeOnce = true
    let rejected = false
    try {
      await Promise.race([
        api.switchAudioMode(true),
        new Promise((_, reject) => setTimeout(() => reject(new Error('transition deadlocked')), 1000)),
      ])
    } catch (error) { rejected = /resume failed/.test(String(error)) }
    return {
      rejected, closed: context.state === 'closed', closeCalls: context.closeCalls,
      oldListeners: window.__elements[0].listenerCount(),
    }
  })
  assert(resume.rejected, 'resume rejection did not settle via fallback')
  assert(resume.closed && resume.closeCalls === 1, 'resume rejection leaked its AudioContext')
  assert(resume.oldListeners === 0, 'resume fallback retained old audio listeners')

  // Replacing an element and shutting down must detach all media listeners.
  const listeners = await page.evaluate(async () => {
    const api = window.__api
    const old = api.audio()
    await api.switchAudioMode(true)
    await api.switchAudioMode(false)
    const active = api.audio()
    const oldCount = old.listenerCount()
    api.disposeHTMLAudioForShutdown()
    return { oldCount, activeCount: active.listenerCount(), unsubscribed: window.__unsubscribed === true }
  })
  assert(listeners.oldCount === 0, 'mode change retained listeners on the old element')
  assert(listeners.activeCount === 0, 'shutdown retained listeners on the active element')
  assert(listeners.unsubscribed, 'shutdown did not unsubscribe the command event')
  await page.close()

  // Partial graph creation and its bypass both fail: source disconnect and
  // AudioContext close must still complete before replacing the media element.
  const partialPage = await harness()
  const partial = await partialPage.evaluate(async () => {
    window.__failWorkletNode = true
    window.__failGainAt = 1
    const api = window.__api
    const old = api.audio()
    let rejected = false
    try { await api.switchAudioMode(true) } catch { rejected = true }
    const context = window.__contexts[0]
    return {
      rejected, closed: context.state === 'closed', closeCalls: context.closeCalls,
      disconnects: context.sources[0]?.disconnectCalls ?? 0,
      oldListeners: old.listenerCount(), replaced: api.audio() !== old,
    }
  })
  assert(partial.rejected, 'injected partial graph failure did not propagate')
  assert(partial.closed && partial.closeCalls === 1, 'partial graph failure leaked AudioContext')
  assert(partial.disconnects > 0, 'partial graph failure did not disconnect the media source')
  assert(partial.oldListeners === 0 && partial.replaced, 'partial graph failure did not replace/detach the media element')
  await partialPage.close()

  // One rejected command must not poison later commands; pending work is bounded.
  const queuePage = await harness()
  const queue = await queuePage.evaluate(async () => {
    const api = window.__api
    const resource = {}
    Object.defineProperty(resource, 'url', { get() { throw new Error('injected command failure') } })
    api.enqueueAudioCommand({ command: 'load', session_id: 41, track: {}, resource, autoplay: false })
    api.enqueueAudioCommand({ command: 'volume', session_id: 41, track: {}, resource: { url: '' }, volume: 0.37 })
    await new Promise(resolve => setTimeout(resolve, 50))
    const volumeAfterFailure = api.audio().volume
    for (let i = 0; i < 100; i++) {
      api.enqueueAudioCommand({
        command: i % 2 ? 'play' : 'pause', session_id: 1000 + i, track: {}, resource: { url: '' },
      })
    }
    return { volumeAfterFailure, pending: api.pending(), maximum: api.maximum() }
  })
  assert(Math.abs(queue.volumeAfterFailure - 0.37) < 0.001, 'queue did not recover after a rejected command')
  assert(queue.pending <= queue.maximum, 'pending command queue exceeded its configured bound')
  await queuePage.close()

  console.log('MUSIC_AUDIO_LIFECYCLE_PASS', JSON.stringify({ resume, listeners, partial, queue }))
} finally {
  await browser.close()
}
