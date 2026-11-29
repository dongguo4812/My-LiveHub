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

type PageSample = {
  page_id: string
  url: string
  route: string
  heap_available: boolean
  heap_used: number
  heap_total: number
  heap_limit: number
  dom_nodes: number
  frame_count: number
  resource_count: number
  frame_json: string
}

type MemoryDiagnosticsOptions = {
  runtimeKind?: string
  sampleIntervalMs?: number
  getRoute?: () => string
}

type TrackedOperation = {
  operationId: string
  name: string
  source: string
  intervalMs: number
  operationType: string
}

const endpoint = '/api/diagnostics/'
const MAX_PENDING_EVENTS = 500

export function createSceneMemoryDiagnostics(options: MemoryDiagnosticsOptions) {
  const pageId = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : String(Date.now().toString(36)) + '-' + Math.random().toString(36).slice(2)
  const nativeFetch = window.fetch.bind(window)
  const pendingEvents: OperationEvent[] = []
  const operations = new Map<string, TrackedOperation>()
  const scheduleCounts = new Map<string, number>()
  let droppedEvents = 0
  let collecting = false
  let disposed = false
  let sampleTimer: ReturnType<typeof setInterval> | undefined
  let flushTimer: ReturnType<typeof setInterval> | undefined
  let statusTimer: ReturnType<typeof setInterval> | undefined
  let activeOperationId = ''
  let registered = false
  let activeExecutions = 0

  function enqueue(event: Omit<OperationEvent, 'page_id' | 'timestamp_unix_ms'>) {
    if (!collecting) return
    if (pendingEvents.length >= MAX_PENDING_EVENTS) {
      pendingEvents.shift()
      droppedEvents++
    }
    pendingEvents.push({ ...event, page_id: pageId, timestamp_unix_ms: Date.now() })
  }

  async function post(path: string, body?: unknown) {
    try {
      await nativeFetch(endpoint + path, {
        method: body === undefined ? 'GET' : 'POST',
        headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
        cache: 'no-store',
        keepalive: true,
      })
    } catch { /* Diagnostics must never interrupt the scene renderer. */ }
  }

  async function refreshStatus() {
    try {
      const response = await nativeFetch(endpoint + 'status', { cache: 'no-store' })
      if (response.ok) {
        const status = await response.json() as { collecting?: boolean }
        collecting = status.collecting === true
      }
    } catch { collecting = false }
  }

  function samplePage(): PageSample {
    const memory = (performance as Performance & {
      memory?: { usedJSHeapSize?: number; totalJSHeapSize?: number; jsHeapSizeLimit?: number }
    }).memory
    const frames = Array.from(document.querySelectorAll('iframe')).map((frame, index) => ({
      frame_id: frame.dataset.layerId || frame.id || String(index),
      name: frame.name || '',
      title: frame.title || '',
      url: frame.src || '',
    }))
    return {
      page_id: pageId,
      url: location.href,
      route: options.getRoute?.() ?? location.pathname + location.search,
      heap_available: Boolean(memory && Number.isFinite(memory.usedJSHeapSize)),
      heap_used: Number(memory?.usedJSHeapSize ?? 0),
      heap_total: Number(memory?.totalJSHeapSize ?? 0),
      heap_limit: Number(memory?.jsHeapSizeLimit ?? 0),
      dom_nodes: document.getElementsByTagName('*').length,
      frame_count: frames.length,
      resource_count: performance.getEntriesByType('resource').length,
      frame_json: JSON.stringify(frames),
    }
  }

  async function flushEvents() {
    if (!collecting || (pendingEvents.length === 0 && droppedEvents === 0)) return
    const events = pendingEvents.splice(0, pendingEvents.length)
    const droppedCount = droppedEvents
    droppedEvents = 0
    try {
      const response = await nativeFetch(endpoint + 'operations', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ events, dropped_count: droppedCount }),
        cache: 'no-store',
        keepalive: true,
      })
      if (!response.ok) {
        pendingEvents.unshift(...events.slice(-MAX_PENDING_EVENTS))
        droppedEvents += droppedCount + Math.max(0, events.length - MAX_PENDING_EVENTS)
      }
    } catch {
      pendingEvents.unshift(...events.slice(-MAX_PENDING_EVENTS))
      droppedEvents += droppedCount + Math.max(0, events.length - MAX_PENDING_EVENTS)
    }
  }

  const originalFetch = window.fetch
  window.fetch = function(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
    const operationId = activeOperationId
    const startedAt = performance.now()
    const request = input instanceof Request ? input : undefined
    const requestURL = request?.url ?? String(input)
    const requestMethod = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    const promise = originalFetch.call(window, input, init)
    if (!operationId) return promise
    return promise.then(response => {
      const duration = Math.max(0, Math.round(performance.now() - startedAt))
      const contentLength = Number(response.headers.get('content-length'))
      enqueue({
        operation_id: operationId,
        event_type: 'request',
        request_url: requestURL,
        request_method: requestMethod,
        status_code: response.status,
        response_bytes: Number.isFinite(contentLength) && contentLength >= 0 ? contentLength : 0,
        response_bytes_known: Number.isFinite(contentLength) && contentLength >= 0,
        duration_ms: duration,
        success: response.ok,
        error: response.ok ? '' : 'HTTP ' + response.status,
      })
      return response
    }, error => {
      enqueue({
        operation_id: operationId,
        event_type: 'request',
        request_url: requestURL,
        request_method: requestMethod,
        duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
        success: false,
        error: error instanceof Error ? error.message : String(error),
      })
      throw error
    })
  }

  function currentHeapUsed(): number | null {
    const memory = (performance as Performance & { memory?: { usedJSHeapSize?: number } }).memory
    const value = Number(memory?.usedJSHeapSize)
    return Number.isFinite(value) && value >= 0 ? value : null
  }

  async function run<T>(operationId: string, callback: () => T | Promise<T>): Promise<T> {
    const operation = operations.get(operationId)
    if (!operation || disposed) return callback()
    const executionId = operationId + ':' + Date.now() + ':' + Math.random().toString(36).slice(2, 7)
    const startedAt = performance.now()
    const heapBefore = currentHeapUsed()
    activeExecutions++
    enqueue({
      operation_id: pageId + ':' + operationId,
      name: operation.name,
      source: operation.source,
      operation_type: operation.operationType,
      event_type: 'started',
      execution_id: executionId,
      interval_ms: operation.intervalMs,
    })
    const previousOperationId = activeOperationId
    activeOperationId = pageId + ':' + operationId
    try {
      const result = callback()
      activeOperationId = previousOperationId
      const value = await result
      const heapAfter = currentHeapUsed()
      enqueue({
        operation_id: pageId + ':' + operationId,
        event_type: 'finished',
        execution_id: executionId,
        duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
        success: true,
        heap_metrics_available: heapBefore !== null && heapAfter !== null,
        heap_before_bytes: heapBefore ?? 0,
        heap_after_bytes: heapAfter ?? 0,
        heap_delta_bytes: heapBefore !== null && heapAfter !== null ? heapAfter - heapBefore : 0,
      })
      return value
    } catch (error) {
      activeOperationId = previousOperationId
      const heapAfter = currentHeapUsed()
      enqueue({
        operation_id: pageId + ':' + operationId,
        event_type: 'finished',
        execution_id: executionId,
        duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
        success: false,
        heap_metrics_available: heapBefore !== null && heapAfter !== null,
        heap_before_bytes: heapBefore ?? 0,
        heap_after_bytes: heapAfter ?? 0,
        heap_delta_bytes: heapBefore !== null && heapAfter !== null ? heapAfter - heapBefore : 0,
        error: error instanceof Error ? error.message : String(error),
      })
      throw error
    } finally {
      activeOperationId = previousOperationId
      activeExecutions = Math.max(0, activeExecutions - 1)
      if (disposed && activeExecutions === 0) {
        void flushEvents().finally(() => {
          if (statusTimer) clearInterval(statusTimer)
          statusTimer = undefined
          if (flushTimer) clearInterval(flushTimer)
          flushTimer = undefined
        })
      }
    }
  }

  function register(operation: TrackedOperation) {
    operations.set(operation.operationId, operation)
    void post('operation/register', {
      page_id: pageId,
      operation_id: pageId + ':' + operation.operationId,
      name: operation.name,
      source: operation.source,
      operation_type: operation.operationType,
      interval_ms: operation.intervalMs,
    })
  }

  function schedule(operationId: string, scheduled: boolean) {
    if (disposed) return
    const previous = scheduleCounts.get(operationId) ?? 0
    const next = scheduled ? previous + 1 : Math.max(0, previous - 1)
    scheduleCounts.set(operationId, next)
    if (previous === 0 && next > 0) {
      void post('operation/schedule', { page_id: pageId, operation_id: pageId + ':' + operationId, scheduled: true })
    } else if (previous > 0 && next === 0) {
      void post('operation/schedule', { page_id: pageId, operation_id: pageId + ':' + operationId, scheduled: false })
    }
  }

  function interval(operationId: string, callback: () => unknown) {
    const operation = operations.get(operationId)
    if (!operation) return setInterval(callback, 1000)
    schedule(operationId, true)
    return setInterval(() => { void run(operationId, callback) }, operation.intervalMs)
  }

  function stopInterval(operationId: string, timer: ReturnType<typeof setInterval> | undefined) {
    if (timer === undefined) return
    clearInterval(timer)
    schedule(operationId, false)
  }

  function start() {
    if (registered || disposed) return
    registered = true
    void MemoryInvestigationService.RegisterPageForCurrentWindow(
      pageId,
      location.href,
      options.getRoute?.() ?? location.pathname + location.search,
      document.title,
      options.runtimeKind || 'webview2',
    ).catch(() => undefined)
    void refreshStatus()
    statusTimer = setInterval(() => { void refreshStatus() }, 2000)
    sampleTimer = setInterval(() => {
      if (collecting && !disposed) void post('page/sample', samplePage())
    }, Math.max(2000, options.sampleIntervalMs ?? 5000))
    flushTimer = setInterval(() => { void flushEvents() }, 2000)
    void post('page/sample', samplePage())
  }

  function stop() {
    if (disposed) return
    disposed = true
    if (sampleTimer) clearInterval(sampleTimer)
    if (activeExecutions === 0 && statusTimer) {
      clearInterval(statusTimer)
      statusTimer = undefined
    }
    if (activeExecutions === 0 && flushTimer) {
      clearInterval(flushTimer)
      flushTimer = undefined
    }
    const cleanup = async () => {
      for (const operation of operations.values()) {
        await post('operation/schedule', { page_id: pageId, operation_id: pageId + ':' + operation.operationId, scheduled: false })
      }
      await flushEvents()
      await post('page/unregister', { page_id: pageId })
      if (activeExecutions === 0 && flushTimer) {
        clearInterval(flushTimer)
        flushTimer = undefined
      }
    }
    void cleanup()
    if (window.fetch !== originalFetch) window.fetch = originalFetch
  }

  return { pageId, start, stop, register, schedule, interval, stopInterval, run }
}
