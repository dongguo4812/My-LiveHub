import { createRequire } from 'node:module'
import { spawn, execFileSync } from 'node:child_process'
import { setTimeout as delay } from 'node:timers/promises'
import path, { resolve } from 'node:path'

const require = createRequire(resolve(process.cwd(), 'package.json'))
const { chromium } = require('playwright')
const origin = 'http://127.0.0.1:8780'
const frontendRoot = process.cwd()
const vitePath = path.join(frontendRoot, 'node_modules', 'vite', 'bin', 'vite.js')
let viteOutput = ''
const vite = spawn(process.execPath, [vitePath, '--config', 'vite.memory-test.config.ts'], {
  cwd: frontendRoot,
  stdio: ['ignore', 'pipe', 'pipe'],
})
vite.stdout.on('data', chunk => { viteOutput += chunk.toString() })
vite.stderr.on('data', chunk => { viteOutput += chunk.toString() })

async function waitForVite() {
  const deadline = Date.now() + 30_000
  while (Date.now() < deadline) {
    if (vite.exitCode !== null) throw new Error('MusicView memory-test Vite server exited early:\n' + viteOutput)
    try {
      const response = await fetch(origin + '/memory-test.html')
      if (response.ok) return
    } catch { /* Vite is still starting. */ }
    await delay(250)
  }
  throw new Error('MusicView memory-test Vite server did not start:\n' + viteOutput)
}

function readRendererMemory(pid) {
  try {
    const raw = execFileSync('powershell.exe', [
      '-NoProfile',
      '-NonInteractive',
      '-Command',
      `$p = Get-Process -Id ${pid} -ErrorAction Stop; Write-Output "$($p.PrivateMemorySize64),$($p.WorkingSet64)"`,
    ], { encoding: 'utf8' }).trim()
    const [privateBytes, workingSetBytes] = raw.split(',').map(Number)
    return { privateBytes, workingSetBytes }
  } catch (error) {
    return { privateBytes: null, workingSetBytes: null, error: String(error) }
  }
}

async function runMode(mode) {
  const browser = await chromium.launch({
    headless: true,
    args: [
      '--disable-background-timer-throttling',
      '--disable-renderer-backgrounding',
      '--disable-backgrounding-occluded-windows',
      '--enable-precise-memory-info',
    ],
  })
  const browserCDP = await browser.newBrowserCDPSession()
  const context = await browser.newContext()
  const page = await context.newPage()
  await page.goto(origin + '/memory-test.html?clock=' + mode, { waitUntil: 'domcontentloaded' })
  await page.waitForFunction(() => {
    return window.__musicViewTestReady === true
      && document.querySelectorAll('.lyrics-detail-line').length >= 250
  }, null, { timeout: 30_000 })
  await page.bringToFront()

  const pageCDP = await context.newCDPSession(page)
  await pageCDP.send('Runtime.enable')
  await pageCDP.send('HeapProfiler.enable')
  const processInfo = await browserCDP.send('SystemInfo.getProcessInfo')
  const renderer = processInfo.processInfo.find(item => item.type === 'renderer')
  if (!renderer) throw new Error('Chromium did not report a renderer process: ' + JSON.stringify(processInfo))

  async function sample(label) {
    await pageCDP.send('HeapProfiler.collectGarbage')
    const heap = await pageCDP.send('Runtime.getHeapUsage')
    const dom = await pageCDP.send('Memory.getDOMCounters')
    const diagnostics = await page.evaluate(() => ({
      ticks: window.__MYLIVEHUB_MUSIC_CLOCK_DIAGNOSTICS__?.ticks ?? -1,
      lyricRows: document.querySelectorAll('.lyrics-detail-line').length,
      lyricTextLength: document.querySelector('.lyrics-detail-list')?.textContent?.length ?? 0,
      progressWidth: document.querySelector('.player-progress-fill')?.getAttribute('style') ?? '',
    }))
    return {
      label,
      heapUsedBytes: heap.usedSize,
      heapTotalBytes: heap.totalSize,
      domNodes: dom.nodes,
      documents: dom.documents,
      jsEventListeners: dom.jsEventListeners,
      rendererPid: renderer.id,
      ...readRendererMemory(renderer.id),
      ...diagnostics,
    }
  }

  // Let the component and mock Wails refresh cycle settle before baseline.
  await delay(10_000)
  const samples = [await sample('baseline')]
  for (let second = 30; second <= 180; second += 30) {
    await delay(30_000)
    samples.push(await sample('playback-' + second + 's'))
  }

  await page.evaluate(() => window.__musicViewNavigateBlank())
  await page.waitForSelector('#blank')
  await delay(5_000)
  const afterUnmount = await sample('after-unmount-and-gc')
  const result = {
    mode,
    rendererPid: renderer.id,
    samples,
    afterUnmount,
    tickCount: afterUnmount.ticks,
    privateBytesDelta: samples[samples.length - 1].privateBytes - samples[0].privateBytes,
    heapUsedDelta: samples[samples.length - 1].heapUsedBytes - samples[0].heapUsedBytes,
    domNodeDelta: samples[samples.length - 1].domNodes - samples[0].domNodes,
  }

  await context.close()
  await browser.close()
  return result
}

try {
  await waitForVite()
  const results = []
  results.push(await runMode('off'))
  results.push(await runMode('on'))
  console.log('MUSIC_VIEW_CLOCK_MEMORY_SOAK ' + JSON.stringify({
    durationSecondsPerMode: 180,
    results,
  }))
} finally {
  vite.kill()
}
