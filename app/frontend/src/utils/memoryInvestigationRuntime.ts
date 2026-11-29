import type { RouteLocationNormalized, Router } from 'vue-router'
import * as MemoryInvestigationService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/memoryinvestigationservice.js'

type OperationEvent = {
  page_id: string
  operation_id: string
  name?: string
  source?: string
  operation_type?: string
  event_type: string
  interval_ms?: number
  timestamp_unix_ms: number
  execution_id?: string
  duration_ms?: number
  success?: boolean
  error?: string
  request_url?: string
  request_method?: string
  status_code?: number
  response_bytes?: number
  response_bytes_known?: boolean
  heap_metrics_available?: boolean
  heap_before_bytes?: number
  heap_after_bytes?: number
  heap_delta_bytes?: number
}

type PageRuntime = {
  pageId: string
  route: string
  collecting: boolean
  disposed: boolean
  events: OperationEvent[]
  droppedEvents: number
  timers: Map<number, TimerRuntime>
  activeExecutions: number
  sampleTimer?: number
  statusTimer?: number
  flushTimer?: number
}

type TimerRuntime = {
  operationId: string
  name: string
  source: string
  intervalMs: number
  registration: Promise<unknown>
  operationType: string
}

type ActiveOperationContext = {
  page: PageRuntime
  timer: TimerRuntime
  operationId: string
  executionId: string
  startedAt: number
  heapBefore: number | null
  pendingRequests: number
  finishRequested: boolean
  finished: boolean
  success: boolean
  error?: unknown
}

const MAX_PENDING_EVENTS = 500
// Keep high-frequency media clocks out of per-tick tracing; evaluate them separately
// so the diagnostic wrapper does not amplify the workload.
const MIN_TRACKED_INTERVAL_MS = 250

export function installMemoryInvestigationRuntime(router: Router) {
  const windowWithFlag = window as Window & { __myLiveHubMemoryDiagnosticsInstalled?: boolean }
  if (windowWithFlag.__myLiveHubMemoryDiagnosticsInstalled) return
  windowWithFlag.__myLiveHubMemoryDiagnosticsInstalled = true

  const nativeSetInterval = window.setInterval.bind(window)
  const nativeClearInterval = window.clearInterval.bind(window)
  const nativeFetch = window.fetch.bind(window)
  const timerMetadata = new Map<number, { page: PageRuntime; timer: TimerRuntime }>()
  let activePage: PageRuntime | null = null
  let activeOperation: ActiveOperationContext | null = null
  let nextTimerID = 0

  function heapUsed(): number | null {
    const memory = (performance as Performance & { memory?: { usedJSHeapSize?: number } }).memory
    const value = Number(memory?.usedJSHeapSize)
    return Number.isFinite(value) && value >= 0 ? value : null
  }

  function enqueue(page: PageRuntime, event: Omit<OperationEvent, 'page_id' | 'timestamp_unix_ms'>) {
    if (!page.collecting) return
    if (page.events.length >= MAX_PENDING_EVENTS) {
      page.events.shift()
      page.droppedEvents++
    }
    page.events.push({ ...event, page_id: page.pageId, timestamp_unix_ms: Date.now() })
  }

  async function flush(page: PageRuntime) {
    if (!page.collecting || (!page.events.length && !page.droppedEvents)) return
    const events = page.events.splice(0, page.events.length)
    const droppedCount = page.droppedEvents
    page.droppedEvents = 0
    try {
      await MemoryInvestigationService.RecordOperationEvents(events, droppedCount)
    } catch {
      page.events.unshift(...events.slice(-MAX_PENDING_EVENTS))
      page.droppedEvents += droppedCount + Math.max(0, events.length - MAX_PENDING_EVENTS)
    }
  }

  async function sample(page: PageRuntime) {
    if (!page.collecting || page.disposed) return
    const memory = (performance as Performance & {
      memory?: { usedJSHeapSize?: number; totalJSHeapSize?: number; jsHeapSizeLimit?: number }
    }).memory
    const frames = Array.from(document.querySelectorAll('iframe')).map((frame, index) => ({
      frame_id: frame.dataset.layerId || String(index),
      name: frame.title || frame.name || '',
      url: frame.src || '',
    }))
    try {
      await MemoryInvestigationService.RecordPageMemorySample(
        page.pageId,
        location.href,
        page.route,
        Boolean(memory && Number.isFinite(memory.usedJSHeapSize)),
        Number(memory?.usedJSHeapSize ?? 0),
        Number(memory?.totalJSHeapSize ?? 0),
        Number(memory?.jsHeapSizeLimit ?? 0),
        document.getElementsByTagName('*').length,
        frames.length,
        performance.getEntriesByType('resource').length,
        JSON.stringify(frames),
      )
    } catch { /* Diagnostics must not interrupt the application. */ }
  }

  function createPage(route: RouteLocationNormalized) {
    if (route.path.startsWith('/scene/')) return null
    const pageId = typeof crypto !== 'undefined' && 'randomUUID' in crypto
      ? crypto.randomUUID()
      : String(Date.now().toString(36)) + '-' + Math.random().toString(36).slice(2)
    const page: PageRuntime = {
      pageId,
      route: route.fullPath,
      collecting: false,
      disposed: false,
      events: [],
      droppedEvents: 0,
      timers: new Map(),
      activeExecutions: 0,
    }
    activePage = page
    void MemoryInvestigationService.RegisterPageForCurrentWindow(
      page.pageId,
      location.href,
      route.fullPath,
      document.title,
      'wails-main-webview',
    ).catch(() => undefined)
    const refreshStatus = async () => {
      try {
        page.collecting = await MemoryInvestigationService.IsCollecting()
      } catch {
        page.collecting = false
      }
    }
    void refreshStatus()
    page.statusTimer = nativeSetInterval(() => { void refreshStatus() }, 2000)
    page.sampleTimer = nativeSetInterval(() => { void sample(page) }, 5000)
    page.flushTimer = nativeSetInterval(() => { void flush(page) }, 2000)
    return page
  }

  function disposePage() {
    const page = activePage
    if (!page || page.disposed) return
    activePage = null
    page.disposed = true
    if (page.sampleTimer !== undefined) nativeClearInterval(page.sampleTimer)
    if (page.timers.size === 0 && page.activeExecutions === 0) {
      if (page.statusTimer !== undefined) nativeClearInterval(page.statusTimer)
      if (page.flushTimer !== undefined) nativeClearInterval(page.flushTimer)
    }
    const cleanup = async () => {
      await flush(page)
      try { await MemoryInvestigationService.UnregisterPage(page.pageId) } catch { /* Best effort during navigation. */ }
    }
    void cleanup()
  }

  function sourceLocation(): string {
    return new Error().stack?.split('\n').slice(2, 7).map(line => line.trim()).join(' | ') || 'callsite unavailable'
  }

  function runTimer<T>(page: PageRuntime, timer: TimerRuntime, callback: (...args: unknown[]) => T, thisArg: unknown, args: unknown[]) {
    const context: ActiveOperationContext = {
      page,
      timer,
      operationId: timer.operationId,
      executionId: timer.operationId + ':' + Date.now() + ':' + Math.random().toString(36).slice(2, 7),
      startedAt: performance.now(),
      heapBefore: heapUsed(),
      pendingRequests: 0,
      finishRequested: false,
      finished: false,
      success: true,
    }
    page.activeExecutions++
    enqueue(page, {
      operation_id: timer.operationId,
      name: timer.name,
      source: timer.source,
      operation_type: timer.operationType,
      event_type: 'started',
      interval_ms: timer.intervalMs,
      execution_id: context.executionId,
    })
    const previous = activeOperation
    activeOperation = context
    let result: T
    try {
      result = callback.apply(thisArg, args)
    } catch (error) {
      activeOperation = previous
      requestTimerFinish(context, false, error)
      throw error
    }
    activeOperation = previous
    if (result && typeof (result as unknown as Promise<unknown>).then === 'function') {
      void Promise.resolve(result).then(
        () => requestTimerFinish(context, true),
        error => { requestTimerFinish(context, false, error); throw error },
      )
    } else {
      requestTimerFinish(context, true)
    }
    return result
  }

  function requestTimerFinish(context: ActiveOperationContext, success: boolean, error?: unknown) {
    context.finishRequested = true
    context.success = success
    context.error = error
    completeTimerIfReady(context)
  }

  function completeTimerIfReady(context: ActiveOperationContext) {
    if (!context.finishRequested || context.pendingRequests > 0 || context.finished) return
    context.finished = true
    const page = context.page
    const after = heapUsed()
    page.activeExecutions = Math.max(0, page.activeExecutions - 1)
    enqueue(page, {
      operation_id: context.operationId,
      event_type: 'finished',
      execution_id: context.executionId,
      duration_ms: Math.max(0, Math.round(performance.now() - context.startedAt)),
      success: context.success,
      error: context.success ? '' : context.error instanceof Error ? context.error.message : String(context.error),
      heap_metrics_available: context.heapBefore !== null && after !== null,
      heap_before_bytes: context.heapBefore ?? 0,
      heap_after_bytes: after ?? 0,
      heap_delta_bytes: context.heapBefore !== null && after !== null ? after - context.heapBefore : 0,
    })
    if (page.disposed && page.timers.size === 0 && page.activeExecutions === 0) {
      if (page.statusTimer !== undefined) nativeClearInterval(page.statusTimer)
      if (page.flushTimer !== undefined) void flush(page).finally(() => nativeClearInterval(page.flushTimer))
    }
  }

  const manualOperationTimers = new Map<string, TimerRuntime>()

  function runNamedOperation<T>(operationKey: string, name: string, source: string, callback: () => T): T {
    const page = activePage
    if (!page || page.disposed) return callback()
    const operationId = page.pageId + ':manual:' + operationKey
    let timer = manualOperationTimers.get(operationId)
    if (!timer) {
      timer = {
        operationId,
        name,
        source,
        intervalMs: 0,
        operationType: 'on-demand',
        registration: MemoryInvestigationService.RegisterOperation(
          page.pageId, operationId, name, source, 'on-demand', 0,
        ).catch(() => undefined),
      }
      manualOperationTimers.set(operationId, timer)
    }
    return runTimer(page, timer, callback, undefined, [])
  }

  const traceWindow = window as Window & {
    __myLiveHubMemoryTrace?: {
      run<T>(operationKey: string, name: string, source: string, callback: () => T): T
    }
  }
  traceWindow.__myLiveHubMemoryTrace = { run: runNamedOperation }

  window.setInterval = function(handler: TimerHandler, timeout?: number, ...args: unknown[]): number {
    const page = activeOperation?.page ?? activePage
    const delay = Math.max(0, Number(timeout ?? 0))
    if (!page || page.disposed || typeof handler !== 'function' || delay < MIN_TRACKED_INTERVAL_MS) {
      return nativeSetInterval(handler, timeout, ...args)
    }
    const source = sourceLocation()
    const operationId = page.pageId + ':timer:' + (++nextTimerID)
    const timer: TimerRuntime = {
      operationId,
      name: handler.name || 'anonymous interval callback',
      source,
      intervalMs: delay,
      operationType: 'interval',
      registration: MemoryInvestigationService.RegisterOperation(
        page.pageId, operationId, handler.name || 'anonymous interval callback', source, 'interval', delay,
      ).catch(() => undefined),
    }
    const wrapped = function(this: unknown, ...callbackArgs: unknown[]) {
      return runTimer(page, timer, handler as (...values: unknown[]) => unknown, this, callbackArgs)
    }
    const timerID = nativeSetInterval(wrapped, delay, ...args)
    timerMetadata.set(timerID, { page, timer })
    page.timers.set(timerID, timer)
    return timerID
  } as typeof window.setInterval

  window.clearInterval = function(timerID?: number) {
    if (timerID !== undefined) {
      const metadata = timerMetadata.get(timerID)
      if (metadata) {
        timerMetadata.delete(timerID)
        metadata.page.timers.delete(timerID)
        void metadata.timer.registration
          .then(() => MemoryInvestigationService.SetOperationScheduled(metadata.page.pageId, metadata.timer.operationId, false))
          .catch(() => undefined)
        if (metadata.page.disposed && metadata.page.timers.size === 0 && metadata.page.activeExecutions === 0) {
          if (metadata.page.statusTimer !== undefined) nativeClearInterval(metadata.page.statusTimer)
          if (metadata.page.flushTimer !== undefined) void flush(metadata.page).finally(() => nativeClearInterval(metadata.page.flushTimer))
        }
      }
    }
    return nativeClearInterval(timerID)
  } as typeof window.clearInterval

  window.fetch = function(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
    const context = activeOperation
    const startedAt = performance.now()
    const request = input instanceof Request ? input : undefined
    const requestURL = request?.url ?? String(input)
    const requestMethod = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    if (!context) return nativeFetch(input, init)
    context.pendingRequests++
    let requestPromise: Promise<Response>
    try {
      requestPromise = nativeFetch(input, init)
    } catch (error) {
      context.pendingRequests = Math.max(0, context.pendingRequests - 1)
      completeTimerIfReady(context)
      throw error
    }
    return requestPromise.then(response => {
      const contentLength = Number(response.headers.get('content-length'))
      enqueue(context.page, {
        operation_id: context.operationId,
        event_type: 'request',
        request_url: requestURL,
        request_method: requestMethod,
        status_code: response.status,
        response_bytes: Number.isFinite(contentLength) && contentLength >= 0 ? contentLength : 0,
        response_bytes_known: Number.isFinite(contentLength) && contentLength >= 0,
        duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
        success: response.ok,
        error: response.ok ? '' : 'HTTP ' + response.status,
      })
      context.pendingRequests = Math.max(0, context.pendingRequests - 1)
      completeTimerIfReady(context)
      return response
    }, error => {
      enqueue(context.page, {
        operation_id: context.operationId,
        event_type: 'request',
        request_url: requestURL,
        request_method: requestMethod,
        duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
        success: false,
        error: error instanceof Error ? error.message : String(error),
      })
      context.pendingRequests = Math.max(0, context.pendingRequests - 1)
      completeTimerIfReady(context)
      throw error
    })
  } as typeof window.fetch

  router.afterEach(to => {
    disposePage()
    createPage(to)
  })

  window.addEventListener('pagehide', disposePage, { once: true })
  window.addEventListener('beforeunload', disposePage, { once: true })
  createPage(router.currentRoute.value)
}
