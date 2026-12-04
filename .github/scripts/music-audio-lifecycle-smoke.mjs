import fs from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'

const require = createRequire(resolve(process.cwd(), 'package.json'))
const { chromium } = require('playwright')
const ts = require('typescript')
const source = fs.readFileSync(resolve(process.cwd(), 'src/services/htmlAudio.ts'), 'utf8')
  .replace(/^import .*;?\r?\n/gm, '')
  .replace(/^export\s+/gm, '')
  // Keep the timeout-path regression fast while exercising the production logic.
  .replace('const AUDIO_CONTEXT_CLOSE_TIMEOUT_MS = 5_000', 'const AUDIO_CONTEXT_CLOSE_TIMEOUT_MS = 25')
const compiled = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.None },
}).outputText

const browser = await chromium.launch({ headless: true, args: ['--autoplay-policy=no-user-gesture-required'] })
const assert = (ok, message) => { if (!ok) throw new Error(message) }

async function harness() {
  const page = await browser.newPage()
  await page.setContent('<!doctype html><html><body></body></html>')
  const prelude = String.raw`
    const Events = { On(_name, callback) {
      window.__eventSubscriptions = (window.__eventSubscriptions || 0) + 1
      window.__handler = callback
      return () => { window.__unsubscribed = true; window.__handler = null }
    } }
    const nativeSetInterval = window.setInterval.bind(window)
    const nativeClearInterval = window.clearInterval.bind(window)
    window.__activeIntervals = new Set()
    window.setInterval = (callback, delay, ...args) => {
      const id = nativeSetInterval(callback, delay, ...args)
      window.__activeIntervals.add(id)
      return id
    }
    window.clearInterval = id => {
      window.__activeIntervals.delete(id)
      nativeClearInterval(id)
    }
    window.__reportCalls = []
    const MusicService = { ReportHTMLAudioEvent: (_session, event) => {
      window.__reportCalls.push(event)
      if (event === 'timeupdate' && window.__holdTimeupdate) return new Promise(() => {})
      if (event === 'pause' && window.__holdPause) return new Promise(() => {})
      return Promise.resolve()
    } }
    class FakeAudio {
      constructor() {
        this.listeners = new Map(); this.attributes = new Map()
        this.paused = true; this.ended = false; this.volume = 1
        this.currentTime = 0; this.duration = 180; this.loadCalls = 0
        this.currentSrc = ''; this.readyState = 0
        window.__elements.push(this)
      }
      addEventListener(t, f) {
        if (!this.listeners.has(t)) this.listeners.set(t, new Set())
        this.listeners.get(t).add(f)
      }
      removeEventListener(t, f) { this.listeners.get(t)?.delete(f) }
      listenerCount() { return [...this.listeners.values()].reduce((n, s) => n + s.size, 0) }
      dispatch(t) { for (const listener of this.listeners.get(t) ?? []) listener({ type: t }) }
      pause() { this.paused = true; this.dispatch('pause') }
      play() { this.paused = false; return Promise.resolve() }
      removeAttribute(n) {
        this.attributes.delete(n)
        if (n === 'src') { this._src = ''; this.currentSrc = ''; this.readyState = 0 }
      }
      getAttribute(n) { return this.attributes.get(n) ?? null }
      set src(v) { this._src = v; this.currentSrc = v; this.attributes.set('src', v) }
      get src() { return this._src || '' }
      load() {
        this.loadCalls++
        if (!this.src) { this.currentSrc = ''; this.readyState = 0; return }
        this.currentSrc = this.src
        if (!window.__deferMetadata) {
          this.readyState = 1
          this.dispatch('loadedmetadata')
        }
      }
    }
    class FakeNode {
      constructor() {
        this.disconnectCalls = 0; this.portCloseCalls = 0; this.gain = { value: 1 }
        const listeners = new Map()
        this.port = {
          addEventListener: (type, listener) => {
            if (!listeners.has(type)) listeners.set(type, new Set())
            listeners.get(type).add(listener)
          },
          removeEventListener: (type, listener) => listeners.get(type)?.delete(listener),
          start() {},
          postMessage: message => {
            if (message?.type === 'dispose') {
              for (const listener of listeners.get('message') ?? []) listener({ data: { type: 'disposed' } })
            }
          },
          close: () => { this.portCloseCalls++ },
        }
      }
      connect() {}
      disconnect() { this.disconnectCalls++ }
    }
    class FakeAudioContext {
      constructor() {
        this.state = 'running'; this.destination = {}; this.closeCalls = 0
        this.suspendCalls = 0; this.resumeCalls = 0
        this.sources = []; this.gains = []; this.worklets = []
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
        this.resumeCalls++
        this.state = 'running'
        return Promise.resolve()
      }
      suspend() {
        this.suspendCalls++
        this.state = 'suspended'
        return Promise.resolve()
      }
      close() {
        this.closeCalls++
        if (window.__hangClose) return new Promise(() => {})
        this.state = 'closed'
        return Promise.resolve()
      }
      createMediaElementSource() { const n = new FakeNode(); this.sources.push(n); return n }
      createGain() {
        if (window.__failGainAt && this.gains.length + 1 === window.__failGainAt) throw new Error('injected createGain failure')
        const n = new FakeNode(); this.gains.push(n); return n
      }
    }
    class FakeAudioWorkletNode extends FakeNode {
      constructor(context) {
        super()
        if (window.__failWorkletNode) throw new Error('injected AudioWorkletNode failure')
        context.worklets.push(this)
        window.__worklets.push(this)
      }
    }
    window.__elements = []; window.__contexts = []; window.__worklets = []
    window.__rejectResumeOnce = false; window.__failWorkletModule = false
    window.__hangClose = false
    window.__deferMetadata = false
    window.HTMLMediaElement = { HAVE_METADATA: 1 }
    window.__failWorkletNode = false; window.__failGainAt = 0
    window.Audio = FakeAudio; window.AudioContext = FakeAudioContext
    window.AudioWorkletNode = FakeAudioWorkletNode
  `
  const postlude = String.raw`
    window.__api = {
      switchAudioMode, enqueueAudioCommand, disposeHTMLAudioForShutdown,
      audio: () => audio, pending: () => pendingCommands.length,
      maximum: () => MAX_PENDING_AUDIO_COMMANDS,
      subscriptions: () => window.__eventSubscriptions || 0,
      activeIntervals: () => window.__activeIntervals.size,
    }
  `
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
        new Promise((_, reject) => setTimeout(() => reject(new Error('transition deadlocked')), 3000)),
      ])
    } catch (error) { rejected = /resume failed/.test(String(error)) }
    return {
      rejected, closed: context.state === 'closed', closeCalls: context.closeCalls,
      oldListeners: window.__elements[0].listenerCount(),
      workletPortCloseCalls: context.worklets[0]?.portCloseCalls ?? 0,
    }
  })
  assert(resume.rejected, 'resume rejection did not settle via fallback')
  assert(resume.closed && resume.closeCalls === 1, 'resume rejection leaked its AudioContext')
  assert(resume.oldListeners === 0, 'resume fallback retained old audio listeners')
  assert(resume.workletPortCloseCalls === 1, 'resume fallback did not close the old Worklet message port')

  // Replacing an element and shutting down must detach all media listeners.
  const listeners = await page.evaluate(async () => {
    const api = window.__api
    const old = api.audio()
    await api.switchAudioMode(true)
    await api.switchAudioMode(false)
    const active = api.audio()
    const oldCount = old.listenerCount()
    api.disposeHTMLAudioForShutdown()
    return {
      oldCount, activeCount: active.listenerCount(), unsubscribed: window.__unsubscribed === true,
      subscriptions: api.subscriptions(), contextClosed: window.__contexts[0]?.state === 'closed',
      workletPortCloseCalls: window.__worklets[0]?.portCloseCalls ?? 0,
    }
  })
  assert(listeners.oldCount === 0, 'mode change retained listeners on the old element')
  assert(listeners.activeCount === 0, 'shutdown retained listeners on the active element')
  assert(listeners.unsubscribed, 'shutdown did not unsubscribe the command event')
  assert(listeners.subscriptions === 1, 'HTMLAudio command event was subscribed more than once')
  assert(listeners.contextClosed && listeners.workletPortCloseCalls === 1, 'shutdown did not close the AudioContext and Worklet port')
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


  // Repeated normalization toggles must leave at most one live context and
  // every retired Worklet port must be closed.
  const cyclesPage = await harness()
  const cycles = await cyclesPage.evaluate(async () => {
    const api = window.__api
    for (let i = 0; i < 4; i++) {
      await api.switchAudioMode(true)
      await api.switchAudioMode(false)
    }
    const contexts = window.__contexts.map(context => ({
      state: context.state, closeCalls: context.closeCalls,
    }))
    const workletPorts = window.__worklets.map(node => node.portCloseCalls)
    api.disposeHTMLAudioForShutdown()
    return { contexts, workletPorts, activeIntervals: api.activeIntervals() }
  })
  assert(cycles.contexts.length === 4, 'normalization toggle cycle created an unexpected number of contexts')
  assert(cycles.contexts.every(item => item.state === 'closed' && item.closeCalls === 1), 'a retired AudioContext remained open after toggling')
  assert(cycles.workletPorts.length === 4 && cycles.workletPorts.every(count => count === 1), 'a retired AudioWorklet message port remained open')
  assert(cycles.activeIntervals === 0, 'shutdown left the 100ms playback timer active')
  await cyclesPage.close()

  // Stopping a track must clear the media URL and reset the element's resource.
  const stopPage = await harness()
  const stop = await stopPage.evaluate(async () => {
    const api = window.__api
    const resource = { url: 'https://media.invalid/audio.mp3' }
    api.enqueueAudioCommand({ command: 'load', session_id: 7, track: {}, resource, autoplay: true })
    await new Promise(resolve => setTimeout(resolve, 30))
    const before = api.audio().src
    api.enqueueAudioCommand({ command: 'stop', session_id: 7, track: {}, resource })
    await new Promise(resolve => setTimeout(resolve, 30))
    const after = api.audio().src
    const paused = api.audio().paused
    const loads = api.audio().loadCalls
    api.disposeHTMLAudioForShutdown()
    return { before, after, paused, loads }
  })
  assert(stop.before.includes('audio.mp3'), 'load command did not attach the test media URL')
  assert(stop.after === '' && stop.paused && stop.loads >= 2, 'stop did not pause and clear the old media resource')
  await stopPage.close()

  // Preserve a graph prepared during the user's click gesture on the first
  // load; rebuilding it here could lose autoplay/user-activation permission.
  const prewarmPage = await harness()
  const prewarm = await prewarmPage.evaluate(async () => {
    const api = window.__api
    await api.switchAudioMode(true)
    const preparedAudio = api.audio()
    const preparedContext = window.__contexts[0]
    api.enqueueAudioCommand({
      command: 'load', session_id: 79, track: {},
      resource: { url: 'https://media.invalid/prewarmed-track.mp3' },
      autoplay: true, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const result = {
      sameContext: window.__contexts.length === 1 && window.__contexts[0] === preparedContext,
      contextOpen: preparedContext.state === 'running',
      sameElement: api.audio() === preparedAudio,
      sourceLoaded: api.audio().src === 'https://media.invalid/prewarmed-track.mp3',
      playing: !api.audio().paused,
    }
    api.disposeHTMLAudioForShutdown()
    return result
  })
  assert(prewarm.sameContext && prewarm.contextOpen, 'first load discarded the prewarmed user-gesture AudioContext')
  assert(prewarm.sameElement && prewarm.sourceLoaded && prewarm.playing, 'first load did not use the prewarmed audio element')
  await prewarmPage.close()

  // Repeated track loads must reuse the same media element, AudioContext,
  // MediaElementAudioSourceNode and Worklet instead of allocating per track.
  const sourceChangePage = await harness()
  const sourceChange = await sourceChangePage.evaluate(async () => {
    const api = window.__api
    const load = (session_id, url) => api.enqueueAudioCommand({
      command: 'load', session_id, track: {}, resource: { url },
      autoplay: true, loudness_normalization: true,
    })
    load(80, 'https://media.invalid/first-track.mp3')
    await new Promise(resolve => setTimeout(resolve, 30))
    const originalAudio = api.audio()
    const originalContext = window.__contexts[0]
    const originalSource = originalContext.sources[0]
    const originalWorklet = window.__worklets[0]

    load(81, 'https://media.invalid/second-track.mp3')
    await new Promise(resolve => setTimeout(resolve, 40))
    const secondTrack = {
      sameAudio: api.audio() === originalAudio,
      sameContext: window.__contexts.length === 1 && window.__contexts[0] === originalContext,
      sameSource: originalContext.sources.length === 1 && originalContext.sources[0] === originalSource,
      sameWorklet: window.__worklets.length === 1 && window.__worklets[0] === originalWorklet,
      contextRunning: originalContext.state === 'running',
      sourceLoaded: originalAudio.src === 'https://media.invalid/second-track.mp3',
      playing: !originalAudio.paused,
    }

    api.enqueueAudioCommand({
      command: 'stop', session_id: 81, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const stoppedState = {
      contextSuspended: originalContext.state === 'suspended',
      contextNotClosed: originalContext.closeCalls === 0,
      sourcePreserved: originalContext.sources.length === 1,
      sameAudio: api.audio() === originalAudio,
      sourceCleared: originalAudio.src === '',
    }

    load(82, 'https://media.invalid/third-track.mp3')
    await new Promise(resolve => setTimeout(resolve, 40))
    const thirdTrack = {
      contextCount: window.__contexts.length,
      sourceCount: originalContext.sources.length,
      workletCount: window.__worklets.length,
      sameAudio: api.audio() === originalAudio,
      sameContext: originalContext.state === 'running',
      sourceLoaded: originalAudio.src === 'https://media.invalid/third-track.mp3',
      playing: !originalAudio.paused,
    }
    api.disposeHTMLAudioForShutdown()
    await Promise.race([
      new Promise(resolve => {
        const deadline = Date.now() + 3000
        const poll = () => {
          if (originalContext.state === 'closed' && originalWorklet.portCloseCalls === 1) return resolve()
          if (Date.now() >= deadline) return resolve()
          setTimeout(poll, 10)
        }
        poll()
      }),
      new Promise(resolve => setTimeout(resolve, 3100)),
    ])
    return {
      secondTrack, stoppedState, thirdTrack,
      contextStateAfterShutdown: originalContext.state,
      contextCloseCalls: originalContext.closeCalls,
      workletPortCloseCalls: originalWorklet.portCloseCalls,
    }
  })
  assert(sourceChange.secondTrack.sameAudio && sourceChange.secondTrack.sameContext
    && sourceChange.secondTrack.sameSource && sourceChange.secondTrack.sameWorklet,
    'second track allocated a new media element, AudioContext, source node or Worklet')
  assert(sourceChange.secondTrack.contextRunning && sourceChange.secondTrack.sourceLoaded && sourceChange.secondTrack.playing,
    'second track did not resume and play through the existing graph')
  assert(sourceChange.stoppedState.contextSuspended && sourceChange.stoppedState.contextNotClosed
    && sourceChange.stoppedState.sourcePreserved && sourceChange.stoppedState.sameAudio
    && sourceChange.stoppedState.sourceCleared,
    'stop did not suspend the reusable graph while clearing the media resource')
  assert(sourceChange.thirdTrack.contextCount === 1 && sourceChange.thirdTrack.sourceCount === 1
    && sourceChange.thirdTrack.workletCount === 1 && sourceChange.thirdTrack.sameAudio
    && sourceChange.thirdTrack.sameContext && sourceChange.thirdTrack.sourceLoaded
    && sourceChange.thirdTrack.playing,
    'third track created additional audio objects instead of reusing the existing graph')
  assert(sourceChange.contextCloseCalls === 1 && sourceChange.workletPortCloseCalls === 1,
    'shutdown did not close the single shared AudioContext and Worklet port')
  await sourceChangePage.close()

  // Pause suspends the shared context without replacing the element or
  // losing the media position. Resume reuses the same graph.
  const pausePage = await harness()
  const pause = await pausePage.evaluate(async () => {
    const api = window.__api
    api.enqueueAudioCommand({
      command: 'load', session_id: 81, track: {},
      resource: { url: 'https://media.invalid/paused.mp3' },
      autoplay: true, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const original = api.audio()
    const context = window.__contexts[0]
    original.currentTime = 47
    window.__holdPause = true
    api.enqueueAudioCommand({
      command: 'pause', session_id: 81, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const pauseState = {
      sameElement: api.audio() === original,
      contextSuspended: context.state === 'suspended',
      contextNotClosed: context.closeCalls === 0,
      sourcePreserved: original.src === 'https://media.invalid/paused.mp3',
      position: original.currentTime,
      paused: original.paused,
      pauseBridgePending: window.__reportCalls.includes('pause'),
    }
    api.enqueueAudioCommand({
      command: 'seek', session_id: 81, track: {}, resource: { url: '' }, position_ms: 73_000,
    })
    await new Promise(resolve => setTimeout(resolve, 10))
    const seekPosition = original.currentTime
    api.enqueueAudioCommand({
      command: 'play', session_id: 81, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const resumed = {
      sameContext: window.__contexts.length === 1 && window.__contexts[0] === context,
      contextRunning: context.state === 'running',
      sameElement: api.audio() === original,
      playing: !api.audio().paused,
      position: api.audio().currentTime,
    }
    api.enqueueAudioCommand({
      command: 'stop', session_id: 81, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const stopped = {
      contextSuspended: context.state === 'suspended',
      contextNotClosed: context.closeCalls === 0,
      sourceCleared: api.audio().src === '',
      paused: api.audio().paused,
    }
    api.disposeHTMLAudioForShutdown()
    return { pauseState, seekPosition, resumed, stopped }
  })
  assert(pause.pauseState.sameElement && pause.pauseState.contextSuspended && pause.pauseState.contextNotClosed,
    'pause replaced or closed the shared graph instead of suspending it')
  assert(pause.pauseState.pauseBridgePending,
    'pause regression did not exercise a pending Go status bridge')
  assert(pause.pauseState.sourcePreserved && pause.pauseState.paused && pause.pauseState.position === 47,
    'pause did not preserve the media source and playback position')
  assert(pause.seekPosition === 73, 'seek while paused did not update the retained media element')
  assert(pause.resumed.sameContext && pause.resumed.contextRunning && pause.resumed.sameElement && pause.resumed.playing && pause.resumed.position === 73,
    'resume did not restore playback through the existing context and media element')
  assert(pause.stopped.contextSuspended && pause.stopped.contextNotClosed && pause.stopped.sourceCleared && pause.stopped.paused,
    'stop did not suspend the context and clear the media resource')
  await pausePage.close()

  // If resume fails and the graph must be closed, playback is restored through
  // a replacement native HTMLAudio element at the same position.
  const resumeFallbackPage = await harness()
  const resumeFallback = await resumeFallbackPage.evaluate(async () => {
    const api = window.__api
    api.enqueueAudioCommand({
      command: 'load', session_id: 85, track: {},
      resource: { url: 'https://media.invalid/resume-fallback.mp3' },
      autoplay: true, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const oldAudio = api.audio()
    const oldContext = window.__contexts[0]
    oldAudio.currentTime = 31
    api.enqueueAudioCommand({
      command: 'pause', session_id: 85, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    window.__rejectResumeOnce = true
    api.enqueueAudioCommand({
      command: 'play', session_id: 85, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 50))
    const result = {
      oldContextClosed: oldContext.state === 'closed',
      elementReplaced: api.audio() !== oldAudio,
      sourceRestored: api.audio().src === 'https://media.invalid/resume-fallback.mp3',
      positionRestored: api.audio().currentTime === 31,
      nativePlaybackStarted: !api.audio().paused,
      contextCount: window.__contexts.length,
    }
    api.disposeHTMLAudioForShutdown()
    return result
  })
  assert(resumeFallback.oldContextClosed && resumeFallback.elementReplaced,
    'resume failure did not retire the unusable Web Audio graph')
  assert(resumeFallback.sourceRestored && resumeFallback.positionRestored && resumeFallback.nativePlaybackStarted,
    'resume failure did not restore native playback and the saved position')
  assert(resumeFallback.contextCount === 1,
    'resume failure unexpectedly created a replacement AudioContext')
  await resumeFallbackPage.close()

  // Natural end clears the media resource and suspends the shared graph.
  const endedPage = await harness()
  const ended = await endedPage.evaluate(async () => {
    const api = window.__api
    api.enqueueAudioCommand({
      command: 'load', session_id: 82, track: {},
      resource: { url: 'https://media.invalid/ended.mp3' },
      autoplay: true, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const original = api.audio()
    const context = window.__contexts[0]
    original.ended = true
    original.dispatch('ended')
    await new Promise(resolve => setTimeout(resolve, 30))
    const result = {
      contextSuspended: context.state === 'suspended',
      contextNotClosed: context.closeCalls === 0,
      sameElement: api.audio() === original,
      sourceCleared: original.src === '',
    }
    api.disposeHTMLAudioForShutdown()
    return result
  })
  assert(ended.contextSuspended && ended.contextNotClosed,
    'natural end closed the shared context instead of suspending it')
  assert(ended.sameElement && ended.sourceCleared,
    'natural end did not clear the media resource on the current element')
  await endedPage.close()

  // A close timeout must not permit a second context. A subsequent normalized
  // load must remain audible through native HTMLAudio.
  const closeTimeoutPage = await harness()
  const closeTimeout = await closeTimeoutPage.evaluate(async () => {
    const api = window.__api
    api.enqueueAudioCommand({
      command: 'load', session_id: 83, track: {},
      resource: { url: 'https://media.invalid/close-timeout.mp3' },
      autoplay: true, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const oldContext = window.__contexts[0]
    window.__hangClose = true
    await api.switchAudioMode(false)
    const disabled = {
      contextStillOpen: oldContext.state !== 'closed',
      closeCalls: oldContext.closeCalls,
      contextCount: window.__contexts.length,
    }
    api.enqueueAudioCommand({
      command: 'load', session_id: 84, track: {},
      resource: { url: 'https://media.invalid/native-fallback.mp3' },
      autoplay: false, loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    api.enqueueAudioCommand({
      command: 'play', session_id: 84, track: {}, resource: { url: '' },
      loudness_normalization: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    const resumed = {
      contextCount: window.__contexts.length,
      nativePlaybackStarted: !api.audio().paused,
      sourcePreserved: api.audio().src === 'https://media.invalid/native-fallback.mp3',
    }
    window.__hangClose = false
    api.disposeHTMLAudioForShutdown()
    return { disabled, resumed }
  })
  assert(closeTimeout.disabled.contextStillOpen && closeTimeout.disabled.closeCalls === 1,
    'injected AudioContext close timeout did not leave the old context pending')
  assert(closeTimeout.disabled.contextCount === 1,
    'disabling normalization created another context before the previous close completed')
  assert(closeTimeout.resumed.contextCount === 1,
    'normalized load created a second context while the old one was still closing')
  assert(closeTimeout.resumed.nativePlaybackStarted && closeTimeout.resumed.sourcePreserved,
    'playback did not fall back to native HTMLAudio after the close timeout')
  await closeTimeoutPage.close()

  // A stalled 100ms Go bridge call must remain a single in-flight request,
  // rather than accumulating one retained Promise per timer tick.
  const bridgePage = await harness()
  const bridge = await bridgePage.evaluate(async () => {
    window.__holdTimeupdate = true
    const api = window.__api
    api.enqueueAudioCommand({
      command: 'load', session_id: 91, track: {},
      resource: { url: 'https://media.invalid/long.mp3' }, autoplay: true,
    })
    await new Promise(resolve => setTimeout(resolve, 30))
    await new Promise(resolve => setTimeout(resolve, 360))
    const timeupdateCalls = window.__reportCalls.filter(event => event === 'timeupdate').length
    api.disposeHTMLAudioForShutdown()
    return { timeupdateCalls, activeIntervals: api.activeIntervals(), subscriptions: api.subscriptions(), unsubscribed: window.__unsubscribed === true }
  })
  assert(bridge.timeupdateCalls === 1, '100ms playback bridge accumulated concurrent timeupdate requests')
  assert(bridge.activeIntervals === 0, 'dispose did not clear the playback sync interval')
  assert(bridge.subscriptions === 1 && bridge.unsubscribed, 'dispose did not release its single Wails event subscription')
  await bridgePage.close()

  // Exercise the real Chromium media pipeline: detached HTMLAudio elements,
  // MediaElementAudioSourceNodes, decoder/player teardown and context suspension.
  const mediaPage = await browser.newPage()
  const mediaSession = await mediaPage.context().newCDPSession(mediaPage)
  const tracingSession = await browser.newBrowserCDPSession()
  async function captureBlinkMediaObjects() {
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
    await tracingSession.send('Tracing.requestMemoryDump', {
      deterministic: true,
      levelOfDetail: 'detailed',
    })
    await tracingSession.send('Tracing.end')
    const completed = await tracingComplete
    const chunks = []
    while (true) {
      const chunk = await tracingSession.send('IO.read', { handle: completed.stream, size: 4 * 1024 * 1024 })
      chunks.push(chunk.base64Encoded ? Buffer.from(chunk.data, 'base64').toString('utf8') : chunk.data)
      if (chunk.eof) break
    }
    await tracingSession.send('IO.close', { handle: completed.stream }).catch(() => {})
    const trace = JSON.parse(chunks.join(''))
    const objects = {
      AudioContext: 0,
      AudioWorklet: 0,
      AudioWorkletNode: 0,
      MediaElementAudioSourceNode: 0,
      HTMLAudioElement: 0,
    }
    const rendererPids = new Set()
    for (const event of trace.traceEvents ?? []) {
      const allocators = event.args?.dumps?.allocators
      if (!allocators) continue
      for (const [name, dump] of Object.entries(allocators)) {
        const className = Object.keys(objects).find(candidate =>
          name.startsWith(`blink_objects/blink_gc/main/${candidate} (`),
        )
        if (!className) continue
        rendererPids.add(event.pid)
        objects[className] += Number(dump.attrs?.object_count?.value ?? 0)
      }
    }
    return { rendererPids: [...rendererPids], objects }
  }
  const mediaPlayers = new Map()
  mediaSession.on('Media.playerCreated', event => {
    mediaPlayers.set(event.player.playerId, { created: 1, destroyed: 0 })
  })
  mediaSession.on('Media.playerEventsAdded', event => {
    for (const item of event.events ?? []) {
      let payload
      try { payload = JSON.parse(item.value ?? '{}') } catch { continue }
      if (payload.event !== 'kWebMediaPlayerDestroyed') continue
      const record = mediaPlayers.get(event.playerId) ?? { created: 0, destroyed: 0 }
      record.destroyed++
      mediaPlayers.set(event.playerId, record)
    }
  })
  await mediaSession.send('Media.enable')
  await mediaPage.setContent('<!doctype html><html><body></body></html>')
  const sampleRate = 48_000
  const frameCount = 4_800
  const wav = Buffer.alloc(44 + frameCount * 4)
  wav.write('RIFF', 0); wav.writeUInt32LE(wav.length - 8, 4)
  wav.write('WAVE', 8); wav.write('fmt ', 12); wav.writeUInt32LE(16, 16)
  wav.writeUInt16LE(1, 20); wav.writeUInt16LE(2, 22)
  wav.writeUInt32LE(sampleRate, 24); wav.writeUInt32LE(sampleRate * 4, 28)
  wav.writeUInt16LE(4, 32); wav.writeUInt16LE(16, 34)
  wav.write('data', 36); wav.writeUInt32LE(frameCount * 4, 40)
  for (let i = 0; i < frameCount; i++) {
    const sample = Math.round(Math.sin(2 * Math.PI * 440 * i / sampleRate) * 4_000)
    wav.writeInt16LE(sample, 44 + i * 4)
    wav.writeInt16LE(sample, 46 + i * 4)
  }
  const mediaURL = `data:audio/wav;base64,${wav.toString('base64')}`
  await mediaPage.evaluate(async src => {
    const context = new AudioContext({ latencyHint: 'playback' })
    const sourceRefs = []
    for (let i = 0; i < 12; i++) {
      if (context.state === 'suspended') await context.resume()
      const element = new Audio()
      element.src = src
      const source = context.createMediaElementSource(element)
      const gain = context.createGain()
      source.connect(gain).connect(context.destination)
      await element.play()
      await new Promise(resolve => setTimeout(resolve, 40))
      element.pause()
      element.removeAttribute('src')
      element.load()
      source.disconnect()
      gain.disconnect()
      sourceRefs.push(new WeakRef(source))
      // Drop every reference to the old element and source while the context
      // remains running. Older Chromium builds retain these nodes until suspend.
    }
    window.__mediaContext = context
    window.__mediaSourceRefs = sourceRefs
  }, mediaURL)
  await mediaSession.send('HeapProfiler.collectGarbage')
  await mediaPage.waitForTimeout(300)
  const retainedWhileRunning = await mediaPage.evaluate(() => window.__mediaSourceRefs.filter(ref => ref.deref()).length)
  const blinkObjectsWhileRunning = await captureBlinkMediaObjects()
  // Suspending the same shared context must release the detached source nodes.
  await mediaPage.evaluate(() => window.__mediaContext.suspend())
  let retainedAfterSuspend = -1
  for (let attempt = 0; attempt < 3; attempt++) {
    await mediaSession.send('HeapProfiler.collectGarbage')
    await mediaPage.waitForTimeout(150)
    retainedAfterSuspend = await mediaPage.evaluate(() => window.__mediaSourceRefs.filter(ref => ref.deref()).length)
    if (retainedAfterSuspend === 0) break
  }
  for (let attempt = 0; attempt < 50; attempt++) {
    const destroyed = [...mediaPlayers.values()].reduce((sum, item) => sum + item.destroyed, 0)
    if (mediaPlayers.size === 12 && destroyed === 12) break
    await mediaPage.waitForTimeout(100)
  }
  const playerCounts = {
    created: mediaPlayers.size,
    destroyed: [...mediaPlayers.values()].reduce((sum, item) => sum + item.destroyed, 0),
  }
  const blinkObjectsAfterSuspend = await captureBlinkMediaObjects()
  assert(retainedAfterSuspend === 0,
    `suspending the shared AudioContext did not release detached MediaElementAudioSourceNodes (running=${retainedWhileRunning}, suspended=${retainedAfterSuspend})`)
  assert(blinkObjectsAfterSuspend.objects.AudioContext === 1,
    'suspending the shared graph did not preserve exactly one reusable AudioContext')
  assert(blinkObjectsAfterSuspend.objects.MediaElementAudioSourceNode === 0
    && blinkObjectsAfterSuspend.objects.HTMLAudioElement === 0,
  'Chromium retained old MediaElementAudioSourceNode or HTMLAudioElement Blink objects after suspension: '
    + JSON.stringify(blinkObjectsAfterSuspend))
  assert(playerCounts.created === 12 && playerCounts.destroyed === playerCounts.created,
    `real Chromium media players were not fully destroyed after source release: ${JSON.stringify(playerCounts)}`)
  await mediaPage.evaluate(() => window.__mediaContext.close())
  await mediaPage.close()

  // Component timer cleanup is verified against the actual Vue source files.
  const musicView = fs.readFileSync(resolve(process.cwd(), 'src/views/MusicView.vue'), 'utf8')
  const musicNavigation = fs.readFileSync(resolve(process.cwd(), 'src/components/MusicNavigation.vue'), 'utf8')
  assert(/statusTimer\s*=\s*setInterval/.test(musicView) && /if\s*\(statusTimer\)\s*clearInterval\(statusTimer\)/.test(musicView), 'MusicView status timer has no unmount cleanup')
  assert(/playbackClockTimer\s*=\s*setInterval/.test(musicView) && /if\s*\(playbackClockTimer\)\s*clearInterval\(playbackClockTimer\)/.test(musicView), 'MusicView playback clock has no unmount cleanup')
  assert(/refreshTimer\s*=\s*setInterval/.test(musicNavigation) && /if\s*\(refreshTimer\)\s*clearInterval\(refreshTimer\)/.test(musicNavigation), 'MusicNavigation queue timer has no unmount cleanup')
  assert(/playbackRefreshInFlight\s*=\s*false/.test(musicView) && /if\s*\(playbackRefreshInFlight\s*\|\|\s*musicViewUnmounted\)\s*return/.test(musicView), 'MusicView polling can create overlapping bridge request chains')
  assert(/musicViewUnmounted\s*=\s*true/.test(musicView), 'MusicView does not invalidate in-flight polling after unmount')

  console.log('MUSIC_AUDIO_LIFECYCLE_PASS', JSON.stringify({
    resume, listeners, partial, queue, cycles, stop, bridge, retainedWhileRunning,
    retainedAfterSuspend, blinkObjectsWhileRunning, blinkObjectsAfterSuspend, playerCounts,
  }))
} finally {
  await browser.close()
}
