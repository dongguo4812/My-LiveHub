import { createApp, h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import 'element-plus/dist/index.css'

const params = new URLSearchParams(window.location.search)
const diagnostics = {
  disablePlaybackClock: params.get('clock') === 'off',
  ticks: 0,
}
;(window as any).__MYLIVEHUB_MUSIC_CLOCK_DIAGNOSTICS__ = diagnostics

const { default: MusicView } = await import('../views/MusicView.vue')

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/music', component: MusicView },
    { path: '/blank', component: { render: () => h('div', { id: 'blank' }, 'blank') } },
  ],
})
await router.push('/music')
await router.isReady()

const app = createApp({ render: () => h('router-view') })
app.use(router)
app.use(ElementPlus)
app.mount('#app')

;(window as any).__musicViewTestReady = true
;(window as any).__musicViewNavigateBlank = () => router.push('/blank')
