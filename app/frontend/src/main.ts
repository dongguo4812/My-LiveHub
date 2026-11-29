import './services/memoryInstrumentation'
import '@wailsio/runtime'
import {recordMemoryComponent} from './services/memoryInstrumentation'
import {startMemoryTrace} from './services/memoryOperationTrace'
import {WriteFrontendLog} from '../bindings/github.com/dongguo4812/My-LiveHub/app/internal/desktop/monitorservice.js'
import {createApp} from 'vue'
import ElementPlus from 'element-plus'
import 'element-plus/dist/index.css'
import 'element-plus/theme-chalk/dark/css-vars.css'
import App from './App.vue'
import router from './router'
import {loadAppearance} from './services/appearance'
import './styles.css'

function formatLogValue(value: unknown): string {
  if (value instanceof Error) return value.stack || value.message
  if (typeof value === 'string') return value
  try {
    const serialized = JSON.stringify(value)
    return serialized === undefined ? String(value) : serialized
  } catch {
    return String(value)
  }
}

function forwardFrontendLog(level: string, values: unknown[]) {
  const message = values.map(formatLogValue).join(' ')
  if (!message) return
  void WriteFrontendLog(level, message).catch(() => {
    // The WebView may already be shutting down; never recurse through console.
  })
}

// Keep the WebView console quiet while retaining application console output in
// the daily application log file.
const mutableConsole = console as unknown as Record<
  'log' | 'info' | 'debug' | 'warn' | 'error' | 'trace',
  (...values: unknown[]) => void
>
for (const [method, level] of [
  ['log', 'INFO'],
  ['info', 'INFO'],
  ['debug', 'DEBUG'],
  ['warn', 'WARN'],
  ['error', 'ERROR'],
  ['trace', 'DEBUG'],
] as const) {
  mutableConsole[method] = (...values: unknown[]) => forwardFrontendLog(level, values)
}
console.assert = ((condition?: boolean, ...values: unknown[]) => {
  if (!condition) forwardFrontendLog('ERROR', ['Assertion failed:', ...values])
}) as typeof console.assert

window.addEventListener('error', event => {
  forwardFrontendLog('ERROR', [
    event.message,
    event.filename ? `(${event.filename}:${event.lineno}:${event.colno})` : '',
    event.error instanceof Error ? event.error.stack || event.error.message : '',
  ])
})
window.addEventListener('unhandledrejection', event => {
  forwardFrontendLog('ERROR', ['Unhandled promise rejection:', event.reason])
})

const app=createApp(App)
const componentInstanceIds=new WeakMap<object,string>()
let nextComponentInstanceId=1
function componentInstanceId(instance:object){let id=componentInstanceIds.get(instance);if(!id){id=`vue-${nextComponentInstanceId++}`;componentInstanceIds.set(instance,id)}return id}
app.mixin({mounted(){const instance=this as object;const type=(this as any).$?.type;recordMemoryComponent(type?.name||type?.__name||'AnonymousComponent',type?.__file||'unknown','mounted',componentInstanceId(instance))},unmounted(){const instance=this as object;const type=(this as any).$?.type;recordMemoryComponent(type?.name||type?.__name||'AnonymousComponent',type?.__file||'unknown','unmounted',componentInstanceId(instance));componentInstanceIds.delete(instance)}})
app.use(router).use(ElementPlus)
void router.isReady().then(async () => {
  // Music playback is owned by the main control window only. Wails events are
  // broadcast to every WebView, so importing htmlAudio in auxiliary windows
  // would create another player that receives the same playback commands.
  if (!router.currentRoute.value.meta.standalone) {
    void startMemoryTrace()
    const [htmlAudio, voiceAudio, live2dMicrophone] = await Promise.all([
      import('./services/htmlAudio'),
      import('./services/voiceAudio'),
      import('./services/live2dMicrophone'),
    ])
    let audioResourcesDisposed = false
    const disposeAudioResources = (reason: string) => {
      if (audioResourcesDisposed) return
      audioResourcesDisposed = true
      console.info('audio lifecycle cleanup started:', reason)
      htmlAudio.disposeHTMLAudioForShutdown()
      voiceAudio.disposeVoiceAudio()
      live2dMicrophone.stopLive2DMicrophone()
    }
    window.addEventListener('pagehide', () => disposeAudioResources('pagehide'), { once: true })
    window.addEventListener('beforeunload', () => disposeAudioResources('beforeunload'), { once: true })
  }
  if (!router.currentRoute.value.path.startsWith('/scene/')) void loadAppearance()
  app.mount('#app')
})
