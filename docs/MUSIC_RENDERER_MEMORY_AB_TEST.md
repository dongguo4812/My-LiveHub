# Music Renderer Memory A/B Test — 2026-12-04

## Purpose

Temporarily disable only the two 100 ms playback-status polling paths on `dev`, then compare a real music playback run against the previous measurements. This is a diagnostic change, not a production fix.

## Changes on dev

- `app/frontend/src/services/htmlAudio.ts`
  - Removed the 100 ms `playbackTimeSyncTimer` that repeatedly called `ReportHTMLAudioEvent("timeupdate")`.
  - Kept native media event reports (`playing`, `pause`, `durationchange`, `waiting`, `stalled`, `ended`, etc.) and explicit one-off `timeupdate` reports used during media-element replacement.
  - Removed the now-unneeded interval cleanup.
- `app/frontend/src/views/MusicLyricsOverlayView.vue`
  - Kept the initial `GetCachedPlaybackStatus()` request on mount.
  - Removed the 100 ms repeated `GetCachedPlaybackStatus()` polling and its timer cleanup.
  - Lyrics playback position and track metadata will not continuously refresh during this diagnostic run; this is expected while polling is disabled.

## Test protocol

1. Build and run the latest `dev` revision. Confirm both changes are present in the running build.
2. Start music playback and leave the app in the same usage state for 30 minutes. Do not compare an idle app against the previous active-playback run.
3. Record memory every 10 seconds using the same `record-memory.ps1` process and system CSV recorder.
4. Identify Renderer PIDs by process command line and record their creation times. Keep the main and lyrics Renderer PID mapping explicit.
5. Compare first-to-last Private Bytes and Working Set, and also inspect the full time series for baseline drift and drops/reclamation. Record CPU, I/O, threads, and handles as supporting metrics.

## Baseline (polling enabled)

Previous active-playback capture: 2026-12-04 18:37:20–19:06:25 (29m05s).

| Renderer role | Previous PID / client ID | Private Bytes change | Working Set change | Approx. Private Bytes rate |
|---|---:|---:|---:|---:|
| Main Renderer | 27564 / client 5 | +134.37 MB | +136.36 MB | +4.62 MB/min |
| Lyrics Renderer | 20352 / client 6 | +26.77 MB | +27.12 MB | +0.92 MB/min |

Old PIDs are historical references only; compare renderer-client-id roles and process creation times, not PID numbers.

## A/B capture (both 100 ms polls disabled)

Files:
- `docs/My-LiveHub-memory-20261204-192834.csv`
- `docs/My-LiveHub-system-20261204-192834.csv`

Observed capture window: 2026-12-04 19:28:34.896–19:47:55.256 (19m20s), 34 samples. This is shorter than the planned 30 minutes. There is also a major sampling gap from 19:28:45.444 to 19:40:06.987 (11m21s), so the complete time-series shape during that interval is unknown.

| Renderer role | New PID / client ID | Private Bytes first → last | Net change | Working Set first → last | Net change |
|---|---:|---:|---:|---:|---:|
| Main Renderer | 21184 / client 5 | 174.22 → 175.27 MB | +1.05 MB | 223.91 → 62.74 MB | -161.17 MB |
| Lyrics Renderer | 27880 / client 6 | 72.66 → 93.84 MB | +21.18 MB | 104.27 → 18.20 MB | -86.07 MB |

Additional time-series observations:
- Main Renderer Private Bytes ranged from 148.01 to 181.12 MB. It repeatedly dropped sharply and rose again; it did not show a sustained first-to-last increase in this capture.
- Lyrics Renderer Private Bytes rose from 72.66 to 88.70 MB by the first sample after the 11m21s gap, then ranged roughly 88.70–95.05 MB and ended at 93.84 MB. The gap prevents determining when the initial increase occurred.
- From 19:40:06.987 to 19:47:55.256 only, main Renderer rose 27.26 MB and lyrics Renderer rose 5.14 MB. This shorter segment is not a substitute for the missing samples or the planned 30-minute run.
- Working Set dropped substantially for both renderers, but this alone does not mean Private Bytes were released; the metrics measure different things.
- Process creation times and command lines consistently identify client 5 and client 6. The capture contains 34 samples rather than the intended approximately 180 samples at 10-second intervals.

## Comparison and current conclusion

- Main Renderer: the net Private Bytes change was only +1.05 MB over 19m20s, versus +134.37 MB over the previous 29m05s. This is a very large reduction in the observed net change and makes the main-renderer 100 ms `timeupdate` reporting path a strong candidate.
- Lyrics Renderer: the net Private Bytes change was +21.18 MB over 19m20s, versus +26.77 MB over the previous 29m05s. Its approximate whole-window rate is 1.10 MB/min, not lower than the previous 0.92 MB/min. Disabling the lyrics overlay 100 ms polling did not produce an evident reduction in this capture.
- This is not yet a controlled causal confirmation: the new capture is shorter than 30 minutes and has an 11m21s sampling gap. First-to-last net change also hides the large drops and rebounds in the main Renderer.
- Current evidence points more strongly to the main Renderer `timeupdate` polling path than to the lyrics overlay polling path, but it does not prove that either is the root cause. The lyrics Renderer still grows and must remain under investigation.

## Next controlled tests

1. Repeat a continuous 30-minute capture with both polls disabled and verify samples are present throughout (approximately 10-second spacing, no long gaps).
2. If the main Renderer result repeats, re-enable only the main Renderer `timeupdate` poll while keeping lyrics polling disabled; compare another equivalent active-playback run.
3. Separately test the lyrics overlay poll only after the main Renderer test, changing one variable per run.
4. Do not declare causality from this single incomplete capture.

## Scope / safety

- No Go backend, media pipeline, Web Audio graph, AudioWorklet, or playback event listener behavior was intentionally changed.
- No production release branch was changed.
- Keep the polling changes diagnostic until controlled re-enable tests establish causality or a safe permanent replacement.

---
# 主 Renderer 真实 100ms 轮询根因测试方案（执行依据）

> 本节是后续测试的唯一执行清单。范围严格限定为主窗口 app/frontend/src/services/htmlAudio.ts 中的真实 playbackTimeSyncTimer。不测试歌词 Renderer，不以独立页面、模拟 Promise、HTTP 代理或手写 postMessage 代替生产调用链。

## 目标调用链（必须逐段验证）

生产代码当前调用链：

1. htmlAudio.ts：window.setInterval(..., 100)，播放中且无请求在途时执行 report('timeupdate')。
2. report()：读取真实 HTMLAudioElement.currentTime/duration，调用生成的 Wails binding MusicService.ReportHTMLAudioEvent(...)。
3. Wails 生成绑定 / WebView2 与 Wails IPC：把参数序列化并送到 Go 服务。
4. app/internal/desktop/music_service.go：MusicService.ReportHTMLAudioEvent()。
5. html_audio_engine.go：bridge.Report() 更新播放快照并通知订阅方（核对实际实现及其分配/引用生命周期）。

任何一段未被真实执行和计数，都不得称为“真实轮询测试”。

## 测试约束

- 使用 dev 的正式前端构建及真实 Wails 主窗口，不用 Playwright 独立创建的 Audio/AudioContext 页面代替。
- 播放同一首可稳定访问、支持 Range 的音频；三个实验阶段保持同一音源、音量、DSP 设置、窗口状态和采样方式。
- 只改变主 Renderer 的 100ms 轮询开关；默认运行仍保持开启。诊断开关只用于测试构建/测试会话，不改变正常用户行为。
- 每个阶段至少 30 分钟，采样间隔 10 秒；先做 5 分钟冒烟确认计数器和采样无误，再跑完整阶段。
- 每阶段开始前记录进程 PID、创建时间、Renderer client ID、WebView2 版本；阶段结束后再次确认 PID 未变。记录主 Renderer Private Bytes、Working Set、CPU、句柄、线程；同步记录 Chromium JS heap（强制 GC 前后）、DOM 节点数及 Chromium memory-infra allocator dump。
- 不能用 Working Set 下降代表释放；主要判断 Private Bytes 斜率、GC 后 JS heap、PartitionAlloc、Blink 对象数、media allocator 与请求生命周期。

## 需要增加的诊断观测（不改变调用语义）

仅在诊断构建启用，正常构建不产生持续日志：

### A. Renderer / TypeScript 侧

在真实 playbackTimeSyncTimer 与 report() 路径增加轻量计数器，按固定时间窗（例如 60 秒）汇总一次，不逐 tick 打日志：

- timer_ticks：定时器触发次数。
- ticks_skipped_in_flight：因 playbackTimeSyncInFlight 跳过次数。
- report_attempts / report_returned_null。
- binding_calls_started / binding_calls_resolved / binding_calls_rejected。
- binding_in_flight_current / binding_in_flight_peak。
- 每次请求 Promise settle 后递减 in-flight；dispose 时记录剩余数。
- 记录实际间隔分布（min/mean/max 或直方图），避免把 100ms timer 误认为每秒固定 10 次。
- 不保存每 tick 的参数、Promise、错误对象或时间戳数组；只保留数值计数和固定大小桶，避免诊断自身制造增长。

必须从 report('timeupdate') 的实际生产调用位置计数，不另建第二个 timer 来模拟。

### B. Wails IPC / Go 服务侧

在真实绑定入口 MusicService.ReportHTMLAudioEvent 与 htmlAudioPlaybackEngine.Report 入口/出口分别增加 atomic 计数：

- wails_binding_entered / wails_binding_returned / wails_binding_errors。
- engine_report_entered / engine_report_returned / engine_report_errors。
- 当前并发数及峰值。
- Go heap：runtime.ReadMemStats 的 HeapAlloc、HeapObjects、Sys、GC 次数；按 60 秒采样，不在每次请求中读 MemStats。
- 诊断结束时输出累计请求数；TS 与 Go 的 binding 调用总数应能对账（考虑阶段边界在途请求）。

计数器使用原子整数或固定字段结构，不将每次调用封装进 slice/channel，不缓存请求对象，不增加新的 goroutine/timer（复用已有诊断采样器或测试控制采样）。

### C. Chromium / WebView2 侧

从真实 My-LiveHub 主窗口 Renderer PID 采集：

- CDP Runtime.getHeapUsage、HeapProfiler.collectGarbage、Memory.getDOMCounters。
- Chromium memory-infra allocator dump：partition_alloc/allocated_objects、partition_alloc/partitions、blink_objects 中 Audio/Media 相关对象、media/webmediaplayer。
- Windows 主 Renderer PID Private Bytes / Working Set。
- 明确区分 Renderer PID 与 Browser/GPU/utility PID；不能把整个 WebView2 进程树的内存混为主 Renderer。

## 实验矩阵（每次只改变一个变量）

每一阶段均用相同生产 Wails 程序、相同媒体和 30 分钟持续播放：

| 阶段 | 主 Renderer 100ms 轮询 | 目的 |
|---|---|---|
| A | 开启，真实 Wails binding | 建立真实调用量、各层分配与内存增长基线 |
| B | 关闭，仅关闭该 interval | 确认内存增长是否依赖该轮询；其他播放行为不变 |
| C | 开启轮询，但测试构建将报告路径切换为本地 no-op（不跨 Wails） | 区分 timer/JS 临时对象成本与 Wails IPC/Go 路径成本；此阶段仅作为同一生产 Renderer 中的受控对照，不作为真实调用链结果 |
| D | 开启真实 Wails binding，并保持 in-flight 防重入 | 重复 A，验证可重复性；若 A/B 差异明显，必须重复一次再判定 |

阶段 C 的 no-op 只能在诊断构建通过显式测试参数选择；生产默认始终走真实 binding。C 不能替代 A/B，也不能单独作为根因结论。

## 每阶段必须产出的结果

每阶段生成机器可读 CSV/JSON 与一份摘要，至少包括：

- 阶段标识、commit SHA、构建标识、音源标识、起止时间、Renderer PID/client ID。
- 实际 timer tick 数、跳过数、binding 调用数、成功/失败数、平均请求耗时、最大 in-flight。
- TS 与 Go 侧请求数对账差值。
- 每 10 秒 Private Bytes / Working Set / JS heap / DOM nodes / PartitionAlloc / media allocator。
- GC 前后 JS heap 与对象数变化。
- Go HeapAlloc / HeapObjects / Sys / NumGC。
- 线性斜率（MB/min）、首末值、最大值、最小值、阶段结束后停止播放并等待 5 分钟的回收趋势。

## 如何据证据定位三类原因

1. **JS 对象 / Promise / 闭包未释放**：A 中 timer/binding 数量持续增加但 in-flight 有界；GC 后 JS heap 或特定对象数仍随累计调用数单调增长；B 显著消除该增长。用 heap snapshot 对比保留路径，指出具体构造点与 retaining path。若 GC 后回落且没有随累计调用数增长的保留对象，不得判为 JS 泄漏。
2. **Wails IPC / 序列化 / Go 侧资源**：TS binding calls 与 Go binding entered 数量对账；如果 TS settle 但 Go 返回数落后，检查挂起调用；若 Go HeapObjects/HeapAlloc 随调用量持续增长，采 heap profile 找到分配栈；若 Go heap 稳定而 Renderer Private Bytes 增长，继续检查 WebView2 IPC/序列化缓冲。必须取得分配栈或对象保留证据，不能只凭 Report() 代码短或 AllocsPerRun 为零排除。
3. **Chromium/WebView2 原生分配器 / 媒体层**：GC 后 JS heap 稳定、Go heap 稳定，但主 Renderer Private Bytes 或 PartitionAlloc/media allocator 随请求数增长；停止轮询后增长停止，停止播放/销毁媒体后相关 allocator 回落或对象销毁。需要用 allocator dump 的具体分区/对象计数确定归属；单纯 Private Bytes 增长不足以归因 Chromium 媒体层。

## 判定标准

- 根因必须同时满足：真实生产调用链被证实执行；对应层指标与累计调用量相关；关闭对应环节后增长显著下降；重复实验可复现；并取得对象保留路径、Go heap profile 或 Chromium allocator 分区证据之一。
- 如果 A/B 无显著差异，结论是“该 100ms 轮询不是本次增长的必要条件”，不能继续归咎于轮询。
- 如果 A/B 有差异但无法定位具体分配层，只能报告“轮询相关，层级未定”，不得宣称修复。
- 测试被取消、缺样、Renderer PID 变化、音源中断、TS/Go 计数无法对账，该阶段判定无效并重跑。
- 任何修复必须先记录修复前的可复现指标，再做最小修改，最后按相同实验矩阵复测；不可先改代码再倒推原因。

## 2026-12-04 执行记录：真实 Wails 主窗口 CDP 接入核查

### 已完成：确认 CI 与 Wails 的真实启动方式

- 已检查 `.github/workflows/desktop-validation.yml`：现有 `formal-client` job 在 `windows-latest` 上生成绑定、构建正式 Windows GUI 可执行文件，但构建后没有启动 My-LiveHub。
- 已检查现有 `webview2-149-native-media-diagnostics` job：它启动的是独立 .NET WebView2 Diagnostics 宿主，不是 My-LiveHub；其数据不能作为本任务真实生产 Renderer 证据。
- 已检查 `app/main.go`：真实主窗口由 `application.New(...)` 创建，主窗口名为 `main-window`；HTMLAudio 生产事件由 `AttachHTMLAudioPlayback(musicService, app)` 接到该窗口。
- Wails v3 的正确 CDP 配置位置是 `application.Options.Windows.AdditionalBrowserArgs`。WebView2 运行时会屏蔽若干环境变量覆盖；因此不依赖 `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` 环境变量。
- 已在 `app/main.go` 加入显式诊断开关：仅当 `MYLIVEHUB_MEMORY_DIAGNOSTICS=1` 时，给 Wails Windows options 增加 `--remote-debugging-port=9222`；正常启动不添加该参数。
- 代码提交：`baf6e8b0b90ecc5b53308e950cb5436fabb85e2e`（dev）。

### 当前仍未完成

- 尚未在 Windows Runner 启动该诊断构建的 My-LiveHub 主程序。
- 尚未证明 CDP 9222 对应 `main-window` 的 Renderer PID/client ID。
- 尚未给真实 HTMLAudio interval、Wails binding、Go engine 加诊断计数。
- 尚未通过 My-LiveHub 自身音乐服务触发自动播放；独立 Playwright 页面不计入。
- 因此目前没有新的真实轮询运行时数据，根因仍未确定。

## 2026-12-04 执行记录：真实 Wails 主 Renderer 测试接入

### 已完成的诊断接入

- `app/main.go`：仅 `MYLIVEHUB_MEMORY_DIAGNOSTICS=1` 时为真正的 Wails WebView2 环境打开 CDP 9222，并允许诊断环境自动播放；普通启动参数不变。
- `html_audio_memory_diag_enabled.go` / `html_audio_memory_diag_disabled.go`：使用 `musicmemorydiag` build tag 增加 Go binding 与 engine 入口/出口计数、in-flight/peak、错误计数和每 60 秒 Go heap 采样；普通构建为空操作。
- `music_service.go`、`html_audio_engine.go`：在真实 `ReportHTMLAudioEvent` 与 `htmlAudioPlaybackEngine.Report` 入口/出口挂接计数。
- `htmlAudio.ts`：仅 Vite 环境变量 `VITE_MUSIC_MEMORY_DIAGNOSTICS=1` 时统计真实 100ms timer ticks、in-flight 跳过、timeupdate report、Wails binding 成功/失败/当前与峰值并发；对外提供固定字段诊断快照，并附真实 Audio 元素的播放状态/时钟。正常构建不启用。
- `StartHTMLAudioMemoryDiagnostic` 仅在诊断 build tag 下通过实际 `htmlAudioPlaybackEngine.LoadResource` 发出媒体 load 命令；由主窗口 runtime-ready 回调触发，绝不创建独立 Renderer。
- 新增 `.github/scripts/wails-main-renderer-memory-smoke.mjs`：通过 Wails 主窗口 CDP target 读取实际生产诊断快照、Renderer PID，并校验音频时钟前进、binding 计数对账和结束时无 in-flight 请求。
- Windows CI 生成 10 分钟 PCM WAV 测试音源并通过本机 HTTP 提供，启动真正的 `bin/My-LiveHub.exe`，主窗口 CDP 运行 120 秒真实 HTMLAudio polling smoke；结束时采集 CDP 对应 Renderer 的 Private Bytes / Working Set。
- 这项测试不再使用独立 .NET WebView2 host、模拟页面或模拟 Promise。独立 .NET 任务即使成功，也不会被计为本任务证据。

### 相关提交

- `baf6e8b0b90ecc5b53308e950cb5436fabb85e2e`：诊断专用 Wails CDP 启动参数。
- `43cf0133297ee64e4611c4ce3578392b7eedde8d`、`dd52edb52fc80d1a04ad48e99c6fa3ad99ddb911`：Go 诊断 build-tag 文件。
- `f51b5d817c4ce9c27d6c0ee960588b8657e877d9`、`9f89243e6adb0b2182fa28706893fd0069f85b08`：真实 Go binding/engine 计数。
- `87ef1c142dec0623e74d8b3ed6ae0a9dd183146a`、`53f421b253a1c4494227f084c8016acb9ef841e6`：真实 Renderer 计数及媒体状态。
- `78b83d0c30ddc44c02710b08b6e6741a64b3df3f`、`020bec0004a9b0bc75eb3de73fc1793a3259ceca`、`0e828be445604fd9c0d613e47a961936ad872fd2`：诊断专用真实播放触发。
- `77e351a6173c64a388dcf15a3210373847adb05a`：诊断环境 WebView2 自动播放策略。
- `f352bf0fb4a8da14e6618c83a0d29931fde3d8c1`：Windows CI 启动真实 Wails 主窗口、生成 WAV 并运行 120 秒 smoke。
- `3a40c72a15586b4e9778d2e7a17e94d321a11ba1`、`6064b555582f50aae48a79cbc26c10285f0ede3c`、`aac41f3b33880a72050f54eb543cd813baaaaac1`：CDP 主 Renderer 采样脚本及 Renderer PID 采集。

### 运行状态与证据边界

- 最新 CI：Desktop validation run `47343809510`（run #5272），已排队，尚未得到构建或运行结果。
- 之前较早的诊断接入提交触发的 run 被后续 push 中断/取消，不能算通过。
- 目前尚无真实 Wails 主 Renderer 运行数据；没有任何一类内存根因被确认或排除。
- 120 秒 smoke 只用于确认生产链真实运行、计数对账和采样链路可用。通过后才进入 A/B 30 分钟阶段，不能把 120 秒结果冒充长期内存结论。

## 2026-12-04 执行记录：真实生产链路 120 秒通过

### 真实 Wails 主 Renderer smoke

- Workflow run：`47349002786`（Desktop validation #5299）。
- Job：`145096248778`（Formal client frontend and Go validation）。
- 结果：前端诊断构建、标准 Go 全量测试、`musicmemorydiag` Go 测试、Windows GUI 构建、真实 Wails Renderer smoke 全部通过。
- 证据 artifact：`15849696914`，名称 `my-livehub-wails-main-renderer-memory`，含完整 JSON、Renderer PID、10 秒进程内存样本和 stdout/stderr。
- 实际 CDP target：`My-LiveHub`，URL `http://wails.localhost/#/`；真实 Renderer PID：`5496`。
- 真实音源：CI 生成的 10 分钟 PCM WAV，经本机 HTTP server 供给生产 HTMLAudio。

### 120 秒 A 阶段数据

- 采样窗口：120 秒，12 组 CDP/Go 样本；Renderer Private Bytes 每 10 秒采样一次，共 12 个进程样本。
- 主 Renderer 100ms timer ticks：`1102`；timeupdate binding started/resolved：`1102/1102`；rejected：`0`；in-flight peak：`1`；skipped ticks：`0`。
- Go timeupdate binding entered/returned：`1102/1102`；Go engine timeupdate entered/returned：`1102/1102`。计数完全对账。
- Go 全部事件 binding/engine 共 `1106` 次；比 timeupdate 多出的 4 次是同一真实播放过程中其它媒体状态事件，不是轮询调用失配。
- Go HeapAlloc：首样本约 `4.28 MB`，末样本约 `2.59 MB`；期间 GC 次数 `4 → 20`，HeapObjects `9027 → 25329`。中间样本在 GC 前后上下波动，HeapAlloc 曾回落至约 `1.16 MB`，没有呈现单调累积。
- JS heap used：首样本约 `6.18 MB`，末样本约 `6.87 MB`，12 个样本范围约 `5.95–8.14 MB`，有明显波动；120 秒不足以证明无泄漏或有泄漏。
- Renderer Private Bytes：首个进程样本约 `55.46 MB`，末样本约 `63.39 MB`（净增约 `7.93 MB`）；全窗口范围约 `51.52–65.72 MB`，中途有回落。
- Renderer Working Set：首样本约 `138.69 MB`，末样本约 `117.93 MB`（下降约 `20.76 MB`）；全窗口范围约 `115.04–149.97 MB`。
- 播放时钟从启动后的 0 推进到约 `109.65 秒`；音频保持播放、readyState=4。确认这是生产主 Renderer 的真实播放和 Wails binding，不是模拟页面。

### 当前判断（仅限已采样范围）

- 已确认每个 100ms timeupdate 调用都能完成返回；没有请求队列积压、没有拒绝、没有持续增长的 in-flight。
- 120 秒样本中 Go HeapAlloc 在 GC 后明显回落，暂时没有看到 Go 堆对象/分配随请求数单调增长的证据。
- JS heap 与 Renderer Private Bytes 均有波动；Private Bytes 净增约 7.93 MB，但样本短、进程 allocator 可能保留已释放内存，不能凭这一段把原因归到 JS、IPC 或 Chromium 原生层。
- **根因仍未找到；任何一层都不能据此排除。**

### 下一阶段：同一 Wails 进程 A/B 30 分钟对照

- 已加入正式 A/B 模式：A 阶段 30 分钟保持真实 100ms polling；B 阶段通过诊断 hook 清除真实 interval，音频继续播放 30 分钟。
- 两阶段每 10 秒采样 JS heap、Go binding/engine counters、Go HeapAlloc/HeapObjects/HeapSys/NumGC，并从 Windows 进程采集对应 Renderer PID 的 Private Bytes / Working Set。
- B 阶段必须证明 timer ticks 和 timeupdate calls 保持不变，同时音频时钟继续前进；否则该阶段无效。
- 当前 A/B workflow 使用 61 分钟、8 kHz/16-bit/mono 的真实 PCM WAV 音源，确保 60 分钟对照期间音频不会自然结束。
- 通过提交信息标记 `[memory-soak]` 启动长测。该标记仅影响诊断 job 的 A/B 时长，不改变正常构建。
- 长测通过后仍需重复 A 阶段（D）确认结果可复现，再根据 A/B/A 的斜率和三层计数对账定位根因。

## 2026-12-04 执行记录：真实 Wails 主 Renderer A/B 60 分钟通过

### 运行身份与有效性

- Workflow run：`47350797294`（Desktop validation #5304），commit：`1af236e257cab9df8f49e93d9c3f4eb04743480e`。
- Job：`145102467830`（Formal client frontend and Go validation），结果 success。
- 真正启动的应用：My-LiveHub Wails GUI 主窗口；CDP target 为 `My-LiveHub` / `http://wails.localhost/#/`。
- Wails app PID：`6368`；CDP 对应的主 Renderer PID：`7984`。整个 A/B 过程跟踪的是同一个 Renderer PID。
- 真实音源：3700 秒 PCM WAV；播放时钟从 0 持续到约 3591.70 秒，跨越 A/B 两阶段，没有因音源结束中断。
- A：30 分钟真实 100ms interval + 真实 Wails Go binding；B：同一窗口、同一音源继续播放 30 分钟，只清除真实 100ms interval。
- 每阶段 180 个 10 秒样本；进程 Private Bytes / Working Set 共 360 个样本。测试脚本和正式 Wails 主窗口，不是独立 .NET WebView2 程序或模拟页面。
- Artifact：`15855543047`（`my-livehub-wails-main-renderer-memory`），包含完整 JSON、Renderer 进程样本及 stdout/stderr。

### A/B 结果

| 指标 | A：轮询开启 | B：轮询关闭、音频继续 |
|---|---:|---:|
| Renderer Private Bytes 首→末 | 56.36 → 116.92 MB | 117.09 → 122.05 MB |
| Private Bytes 净变化 | +60.56 MB | +4.96 MB |
| Private Bytes 线性斜率 | +1.792 MB/min | +0.169 MB/min |
| Renderer Working Set 首→末 | 139.65 → 111.91 MB | 112.86 → 50.09 MB |
| JS heap used 首→末 | 6.40 → 7.57 MB | 8.15 → 7.73 MB |
| JS heap used 观测范围 | 5.82–9.18 MB | 6.15–9.11 MB |
| Go HeapAlloc 首→末 | 4.26 → 2.11 MB | 3.19 → 3.25 MB |
| Go HeapAlloc 观测范围 | 1.12–4.26 MB | 1.12–3.40 MB |

- A 阶段 timer ticks 从 2 增至 17911；timeupdate binding 从 1 增至 17910，约 10 次/秒。
- B 阶段 timer ticks 固定为 18011，timeupdate binding 固定为 18010；音频时钟仍从约 1800.75 秒前进至 3591.70 秒。
- 最终 Renderer / Go binding / Go engine 的 timeupdate 次数均为 `18010`；resolved/returned 全部对账，rejected/errors 为 0，in-flight 最终为 0、峰值为 1。
- Go GC 次数由 A 阶段起始的 4 增至 A 结束的 280，B 结束时为 340。Go HeapAlloc 多次 GC 后回落，没有随 timeupdate 数单调累积。
- Renderer Private Bytes 的 A 阶段斜率约为 B 阶段的 10.6 倍；B 阶段仍有约 0.169 MB/min 的较低残余增长，说明进程其它活动/分配也存在。

### 当前根因判断

- **已获得强 A/B 证据：主 Renderer Private Bytes 的主要增长与真实 100ms timeupdate → Wails binding 调用开启高度相关。** 同一进程持续播放时，关闭轮询后增长斜率从约 1.792 降至 0.169 MB/min，约降低 90.6%。
- Go HeapAlloc 在两阶段都受 GC 明显回收，末值没有随轮询累计；Go binding / engine 请求也全部返回且没有积压。当前证据不支持“Go 业务层保留每次 timeupdate 对象”是主要原因。
- JS heap 的变化幅度远小于 Renderer Private Bytes，且 B 阶段没有继续上升；但当前仅有常规 heap used 采样，尚未做强制 GC 后的 retained-heap 快照，因此不能绝对排除 JS 对象保留。
- **目前最可能的范围是 Wails IPC / WebView2 / Chromium Renderer 原生分配路径**，而不是 Go engine 的 snapshot 业务逻辑。Private Bytes 是进程级指标，不能单独区分 IPC 序列化临时分配、Chromium 分配器缓存、Blink/其他原生组件；尚不能宣称已经定位到具体 native 对象或具体分配调用点。
- 下一步必须保持真实 Wails 主窗口，增加可用的 Chromium heap/PartitionAlloc/Blink native memory 细分采样，或对同一真实 binding 增加仅诊断的序列化/IPC 分层对照；并重复 A/B/A，确认斜率可复现后再锁定具体分配层和修复点。不得把当前结果表述成已经完成根因修复。

## 当前执行状态

- [x] 核对真实前端入口：htmlAudio.ts 的 100ms interval 调用 report('timeupdate')。
- [x] 核对真实 Wails 绑定方法：MusicService.ReportHTMLAudioEvent 转发给 htmlAudioPlaybackEngine.Report。
- [x] 核对 html_audio_engine.go 的 Report 生命周期：持有 e.mu 更新固定 PlaybackSnapshot；timeupdate/durationchange/waiting/stalled 只更新 PositionMS/DurationMS，不创建逐请求队列、不保留每次事件对象；当前代码路径未发现随 tick 累积的 slice/map/channel。此为静态代码审查，不等于运行时排除。
- [ ] 增加诊断构建专用的 TS 计数器，并确保不保存逐 tick 对象。
- [ ] 增加 Go 绑定入口与 engine 入口/出口计数及定时 heap 指标。
- [ ] 在真实 Wails 主窗口接入 CDP/Windows 进程采样；验证 PID/client ID 对应关系。
- [ ] 先跑 5 分钟冒烟，验证 TS/Go 计数对账、采样完整性和真实音频播放。
- [ ] 完成 A：真实轮询开启 30 分钟。
- [ ] 完成 B：仅主 Renderer 轮询关闭 30 分钟。
- [ ] 完成 C：轮询开启、仅报告路径 no-op 30 分钟。
- [ ] 完成 D：重复真实轮询开启 30 分钟。
- [ ] 对比各层斜率、heap/allocator 与请求数量，形成根因结论。
- [ ] 如找到根因，先复核证据，再最小修复，并完整复测。


## 2026-12-05：Chromium CDP 细分采样与 A/B/A 接入

### 本次代码改动（待 CI 实际运行验证）

- 真实 Wails 主 Renderer CDP 脚本增加能力探测：`Runtime.getHeapUsage`、`HeapProfiler.collectGarbage`、`Memory.getDOMCounters`、`Performance.getMetrics`。每项方法单独记录是否支持及原始错误；不支持的 Chromium/WebView2 指标不会伪造。
- 每个实验阶段开始和结束时，先读取 GC 前 heap，再请求强制 GC，随后读取 GC 后 heap、DOM counters 和 Performance metrics。该对照用于检查 GC 后仍保留的 JS heap，不等价于完整 heap snapshot/retaining path。
- 真实 Renderer smoke 参数扩展为 A1/B/A2；正式 memory-soak 仍在同一个 Wails 主窗口、同一 Renderer 和持续播放音源下运行 30/30/30 分钟。B 只停止真实 interval，A2 通过生产模块诊断 hook 重新启动同一轮询。
- `htmlAudio.ts` 仅在诊断 hook 中增加 `start_polling`，复用同一 tick 函数；正常产品行为不变。
- **尚未完成的验证**：当前提交尚未跑 CI；还没有 CDP 能力结果、GC 前后实测值或 A/B/A 斜率数据。此改动不构成根因结论或修复。


## 2026-12-05：分层隔离测试（修复 #5310 冒烟脚本初始化缺陷）

### #5310 运行结果与测试框架问题

- Run：`47448752977`，Job：`145444943506`，真实 Wails 窗口已启动，真实音源播放正常。
- A1 阶段约 110 秒内完成约 1,097 次真实 timeupdate Wails binding 调用；Renderer 与 Go binding/engine 计数一致，0 rejected，in-flight peak=1。
- 失败原因不是产品播放或内存异常：页面初始加载阶段第一次采样时诊断 hook 尚未安装，脚本把该样本的 `diagnostics: null` 放入数组，最后验证阶段直接读取 `null.report_attempts` 并抛 TypeError。长测没有执行完，不能算 A/B/A 证据。
- 本次修正：等待真实音乐诊断 hook 和播放启动完成后才开始阶段采样；验证阶段过滤 hook 尚未就绪的初始样本，且要求每阶段至少两个有效样本。

### 新的分层对照设计（待 CI 实测）

同一个真实 Wails 主窗口、同一 Renderer、同一 HTMLAudio 音源，依次执行：

1. **A1-full（15 分钟）**：生产 100ms tick → `MusicService.ReportHTMLAudioEvent` → `htmlAudioPlaybackEngine.Report`。
2. **B-ipc-noop（15 分钟）**：同一 100ms tick → 诊断专用 `MusicService.ReportHTMLAudioMemoryDiagnosticNoop`，只经过 Wails generated binding/IPC，不进入 playback engine。
3. **C-local（15 分钟）**：同一 100ms timer 只增加本地计数，不创建 Wails 请求或 Promise，不触碰 Go。
4. **A2-full（15 分钟）**：重新执行完整生产路径，验证 A1 结果可复现。

判读边界：
- full 明显增长、IPC-noop 同样增长、local 不增长：增长发生在 Wails IPC / binding 序列化或其 Renderer 接收路径，需再做协议/对象分配细分。
- full 增长而 IPC-noop/local 不增长：重点转向 Go binding 之后的 playback engine 调用或 full 请求参数/返回处理；Go heap counters 用于继续排除/确认。
- local 同样增长：优先检查 Renderer timer/JS 执行本身及 Chromium allocator，而非 Wails IPC。
- CDP GC 前后 heap、DOM counters、Performance metrics 作为辅助；不支持的 CDP 方法记录为 unsupported，不伪造结果。

诊断 no-op binding 仅在 `musicmemorydiag` 构建中由测试显式调用，不改变正常产品流程。尚未运行完成前不下根因结论、不修复产品路径。


### 分层测试执行触发

- 采用 15 分钟 × 4 阶段，共 60 分钟：A1-full / B-ipc-noop / C-local / A2-full。
- 音源为 3700 秒，覆盖完整 3600 秒测试窗口。
- 修正阶段总时长计算：B-ipc-noop 与 C-local 都使用 phaseBSeconds，故总时长必须为 `phaseA + 2*phaseB + phaseA2`；已在 smoke 脚本中修正。
- 本次提交使用 `[memory-soak]` 标记触发完整 Windows Wails 主 Renderer 分层长测。


## 2026-12-05：改为短测预检，正式长测需用户确认

- Windows 真实 Wails 主 Renderer 分层测试固定为四阶段短测：A1-full 30 秒、B-ipc-noop 30 秒、C-local 30 秒、A2-full 30 秒，总计 120 秒。
- 删除通过提交信息 `[memory-soak]` 或 `workflow_dispatch` 自动切换到 60 分钟长测的逻辑。任何 push、提交信息或手动触发工作流都只执行短测。
- 短测必须完成真实主窗口启动、同一 Renderer/音源持续播放、四阶段模式切换、各阶段有效采样、Renderer/Go full 与 no-op 计数器对账、in-flight 清零、GC/DOM/Performance 能力采样及 Artifact 上传。
- 短测 CI 通过后暂停；不自动启动正式 60 分钟测试。只有用户明确确认后，才单独将四阶段改为 15 分钟并触发正式长测。
- 短测失败时先分析日志与 Artifact、修复后重跑短测；不得让用户承担未经短测验证的 60 分钟失败成本。
- 短测只验证实验链路和数据完整性，不用于判断内存增长根因，也不代替正式长测。


## 2026-12-05：四阶段各 10 分钟真实 Wails Renderer 分层测试结果

### 运行有效性

- Workflow：Desktop validation #5327，Run `47454943375`；commit：`f43e0b775a94ba41b0628b020c992a1abf79ca2c`；Formal client frontend and Go validation、真实 Wails 主 Renderer 测试及 Artifact 上传均成功。
- Artifact：`15905703825`（`my-livehub-wails-main-renderer-memory`），包含 240 组 10 秒样本、Renderer 进程样本及 stdout/stderr；stderr 为空。
- 真实 Wails target：`http://wails.localhost/#/`；app PID `7512`；全程同一主 Renderer PID `7532`。
- 四阶段实际采样总时长 2400 秒：A1-full 600 秒、B-ipc-noop 600 秒、C-local 600 秒、A2-full 600 秒。真实 3700 秒 PCM 音源持续播放，时钟从约 0.1 秒推进至约 2390.0 秒，没有暂停或自然结束。
- CDP `HeapProfiler.collectGarbage`、`Memory.getDOMCounters`、`Performance.getMetrics` 均可用；`unsupported_cdp_methods=[]`。
- 注意：Artifact 的 `phase_boundaries` 只有 7 条，缺少 A2-full 结束时的 GC/DOM/Performance 边界记录。A2 仍有完整 600 秒的 10 秒进程与诊断样本，因此 Private Bytes 阶段斜率可计算；但不能报告 A2 结束时的强制 GC 后 heap 数值。

### Private Bytes / Working Set

以下是同一个 Renderer PID 的进程采样，斜率为阶段内对 10 秒样本做线性回归：

| 阶段 | Private Bytes 首 → 末 | 净变化 | 线性斜率 | Working Set 首 → 末 |
|---|---:|---:|---:|---:|
| A1-full | 55.46 → 94.23 MB | +38.78 MB | **+3.75 MB/min** | 144.01 → 85.39 MB |
| B-ipc-noop | 95.32 → 97.43 MB | +2.11 MB | -0.07 MB/min | 86.78 → 96.65 MB |
| C-local | 99.59 → 101.28 MB | +1.69 MB | +0.67 MB/min | 98.68 → 49.99 MB |
| A2-full | 102.83 → 126.22 MB | +23.39 MB | **+2.35 MB/min** | 51.25 → 120.39 MB |

### 调用计数与对账

- A1-full 与 A2-full 均持续执行真实生产 100ms tick → `MusicService.ReportHTMLAudioEvent` → `htmlAudioPlaybackEngine.Report`；两轮都各产生约 5900 次 timeupdate 调用。TS binding started/resolved、Go binding entered/returned、Go engine entered/returned 均对账。
- B-ipc-noop 阶段执行约 6000 次诊断专用 Wails no-op binding，Go 侧 `noop_binding_entered/returned` 均为 6000；没有新增 timeupdate engine 调用。
- C-local 阶段本地 timer 计数约 6000 次，不新增 Wails binding 或 Go 调用。
- 全程 rejected/errors 为 0；binding 与 Go engine in-flight 最终均为 0，峰值为 1。真实音频播放时钟连续推进。
- Go HeapAlloc 在各阶段均波动并经 GC 回落：A1 约 1.41→1.77 MB；B 约 2.88→2.32 MB；C 约 3.26→2.06 MB；A2 约 2.66→1.32 MB。Go GC 次数从 5 增至 301，没有观察到 Go HeapAlloc 随调用量持续累积。

### CDP GC / DOM 观测

- A1 强制 GC 后 JS heap used：阶段开始 4.245 MB，阶段结束 4.885 MB（+0.640 MB）。
- B-ipc-noop：4.871→4.981 MB（+0.110 MB）。
- C-local：4.940→5.305 MB（+0.365 MB）。
- 上述为 CDP 强制 GC 后的 heap used 对照，不是 HeapSnapshot，也没有 retaining path；不能单独据此判定对象泄漏。
- Documents 始终为 1，JS event listeners 始终为 178；DOM nodes 在 591–592 间变化，没有持续增长迹象。
- A2 结束边界未记录，因此没有 A2 结束 GC 后 heap 值，不能补算或推测。

### 当前根因判断

- **已将主要增长范围从“Wails IPC 通用调用成本”进一步缩小到完整生产 timeupdate 调用路径。** A1 与 A2 两轮真实完整路径都出现明显 Private Bytes 增长（+3.75、+2.35 MB/min）；只经过 Wails IPC 的 no-op 阶段没有持续正斜率（-0.07 MB/min）；本地 timer 阶段只有较低残余增长（+0.67 MB/min）。
- 因此，单纯每 100ms 触发 Wails binding/IPC 并不足以复现主要增长。重点应转向 `ReportHTMLAudioEvent` 的真实参数/返回处理，或 Go engine 的 `Report` 路径及其触发的 WebView2/Chromium embedder/native 生命周期；不能再把“Wails IPC 本身”当成已证实根因。
- Go HeapAlloc、请求 in-flight 和 DOM/listener 数量没有显示随调用次数持续累积；这降低了 Go 堆对象滞留、请求积压和 DOM/listener 泄漏作为主要原因的可能性，但不等于绝对排除。
- **结论：已经定位到“完整生产 ReportHTMLAudioEvent 路径相关”，尚未定位到具体分配对象/函数，也尚未修复。** 当前证据还不能区分 Go engine 调用自身、真实参数/结果序列化差异、WebView2 embedder 或 Chromium native 分配。
- 下一步应在不改变真实调用语义的前提下，进一步对照真实 Report binding 的参数/返回与 engine.Report 入口/出口；同时补齐 A2 结束 GC 边界，并取得可归因的 Chromium native allocator / memory-infra 分区或对象保留证据。只有找到具体分配栈/对象后才能做最小修复。



## 2026-12-05 纠正排查方向：增长不要求执行 engine.Report

### 用户明确纠正的结论

- **主要 Private Bytes 增长不需要执行 `htmlAudioPlaybackEngine.Report()` 就能复现。**
- 因此 `htmlAudioPlaybackEngine.Report()` 内部的状态更新逻辑不是当前主要增长的必要条件；不得把它当作首要嫌疑，更不得先修改其状态更新逻辑。
- 当前应优先追查生产调用共有部分：Wails binding 参数传输/序列化、Go binding 参数接收、Promise settle 与返回值处理，以及这些过程触发的 Renderer/WebView2 原生资源生命周期。

### 对此前实验结论的修正

- 2026-12-04 的 10 分钟 B-ipc-noop 使用的是无参数、立即返回的独立 noop binding。它没有复现主要增长，只能说明这个简化 noop 不足以代表生产事件接口；**不能据此排除生产参数/返回处理路径**。
- 后续新增的 `ReportHTMLAudioEventDiagnosticBindingOnly(sessionID, event, positionMS, durationMS, message) error` 使用与生产 `ReportHTMLAudioEvent` 相同的参数形状和 `error` 返回形状，经过服务层锁与 engine 类型检查，但不调用 `bridge.Report()`。
- CI run `47464106624` 的真实 Wails 主 Renderer Artifact `15907753614` 已确认 binding-only 阶段执行并与 Go 端计数对账；但该轮每阶段仅 30 秒，属于 CI 冒烟验证，不能用于计算稳定的长期内存斜率，也不能替代正式时长对照。
- 因此此前“完整生产 ReportHTMLAudioEvent 路径相关”的表述需要收窄：当前证据指向生产 binding 的参数/返回处理及其周边生命周期；engine.Report 不是必要条件。后续实验必须以同签名 binding-only 为关键对照。

### 最新 Chromium trace 能力与限制

- 真实 Wails 主 Renderer 已成功启动 `disabled-by-default-memory-infra` trace；Artifact 中 trace 完整，`dataLossOccurred=false`，包含 PartitionAlloc、BlinkObjectCounters、WebMediaPlayer_MainThread、IPCChannel 等 provider 的采样活动。
- 阶段边界的 9 次 `Tracing.requestMemoryDump` 均成功。
- 但当前导出的 trace 主要是 dump/provider 执行事件，没有可直接比较的 allocator 分区字节数、对象计数快照或具体分配栈；因此不能据此声称已经定位到 Chromium 的某个 allocator。
- 该轮 CI 仅 120 秒，进程采样只有 13 组，适合验证真实 Wails/CDP/trace 链路，不适合判断持续增长根因。

### 当时提出的下一步实验（已作废，禁止重复执行）

以上实验建议已被后续真实调用链检查取代。用户明确要求不重复已完成实验、不再增加 A/B 测试；后续只检查当前 100ms 调用链的代码，发现问题直接修改实现。

**当时状态记录：根因尚未定位，尚未修复。**


## 2026-12-05 代码调用链深挖：Wails 3.1.0 binding 的真实传输与生命周期

本节只追踪 100ms timeupdate 所经过的生产 Wails binding 路径；没有新增实验，没有修改生产代码。

### 已从源码确认的真实调用链

1. `app/frontend/src/services/htmlAudio.ts` 的 `playbackTimeSyncTick()` 每次调用 `report('timeupdate')`。
2. `report()` 调用生成绑定 `MusicService.ReportHTMLAudioEvent(...)`，参数为 `activeSession, event, positionMS, durationMS, message`。
3. 仓库锁定 `@wailsio/runtime = 3.1.0`，Go 依赖 `github.com/wailsapp/wails/v3 v3.1.0`。Wails 3.1.0 的 `calls.ts` 中 `ByID()` → `Call()`：
   - 为每次调用生成 nanoid call-id；
   - 将 resolve/reject 放入 `callResponses`；
   - 通过 `newRuntimeCaller(objectNames.Call)` 发送；
   - request settle 后删除 `callResponses` 对应项并 resolve/reject 返回的 CancellablePromise。
4. Wails 3.1.0 的 `runtime.ts` 中 `runtimeCallWithID()` 默认不是直接 postMessage：它把请求 JSON.stringify 后，通过 `fetch(runtimeURL(), {method:'POST', ...})` 发到 Wails runtime HTTP endpoint；成功响应再走 `response.json()` 或 `response.text()`。
5. Go 端 `messageprocessor_call.go`：
   - 注册 `runningCalls[call-id]`；
   - defer 删除 `runningCalls` 和对应 `windowCalls`；
   - defer cancel 请求 context；
   - 调用绑定方法并将结果返回。
6. Windows 生产 WebView2 路径（Wails v3.1.0）还会经过 `request_cancellation_windows.go`：
   - 对 `wails.localhost` 启用 CDP `Fetch.enable` 和 `Network.enable`；
   - 每个被拦截请求建立 RequestTracker token，再通过 `Fetch.continueRequest` 添加请求标识头；
   - `webview_window_windows.go` 的 `processRequest()` 创建 WebView2 Request/Response/Deferral COM 对象并调用 `tracker.Wrap()`；
   - AssetServer 完成请求后调用 `Request.Close()`；
   - `request_windows.go` 释放 body IStream、response COM 对象并 Complete/Release deferral；
   - `Network.loadingFinished/Failed` 也会通过 `tracker.Cancel()` 清理请求 token。
7. Windows 响应体由 `responsewriter_windows.go` 缓冲后调用 `PutByteContent()`；`ICoreWebView2WebResourceResponse.PutByteContent()` 用 `SHCreateMemStream` 创建 IStream，并在 PutContent 后释放本地引用。

### 当前代码审查发现

- 生产每次 100ms tick 都会创建一次 Wails HTTP binding 请求，而不是只在 JS 内部更新一个变量。该请求会穿过 Chromium fetch、WebView2 Fetch/Network interception、COM WebResourceRequested/Response/Deferral 生命周期。这是当前增长不依赖 `htmlAudioPlaybackEngine.Report()` 的最直接公共路径。
- Wails JS `callResponses`、Go `runningCalls/windowCalls`、RequestTracker 和 WebView2 Request/Response/Deferral 在源码中均存在明确的完成清理路径；目前没有源码证据证明这些 map/COM 引用遗漏释放。不能把它们直接定为泄漏点。
- `htmlAudio.ts` 仍存在每次 timeupdate 多层 Promise 链：Wails 返回 CancellablePromise；`report()` 对其调用 `.catch()`（诊断模式调用 `.then()`）；`playbackTimeSyncTick()` 再调用 `.finally()`。这是可确认的额外 Promise/回调分配，但现有资料尚不能证明它是持续 Private Bytes 增长的根因。
- Wails Go `processCallMethod()` 还会对每次绑定调用执行 `json.Marshal(options.Args)`，并在 defer 中执行 `json.Marshal(result)` 以准备 Debug 日志参数；即使生产 logger 写入 discard，这两次 Marshal 仍在调用路径中发生。它发生在 Go 宿主进程，不是 Renderer Private Bytes 的直接解释，因此当前不把它当作 Renderer 增长根因。

### 当前精确定位状态

- 已定位到的必要公共路径：**每 100ms 一次 Wails HTTP binding 请求 + Windows WebView2 Fetch/Network 拦截 + WebResourceRequested COM 请求/响应处理 + Promise 完成链**。
- 已排除：`htmlAudioPlaybackEngine.Report()` 不是主要增长的必要条件；Wails JS/Go 请求映射表有显式 settle 清理路径。
- 尚未定位：WebView2/Chromium 在上述高频 HTTP 请求处理中的哪一个 native 对象/分配器保留了内存。现有 memory-infra trace 只有 provider 活动和 dump 成功记录，没有可归因的分配字节或 retaining stack。
- 下一步只继续读这一条链的具体 Windows COM/HTTP transport 实现与生命周期；不再重复 A/B，不检查音乐其他模块，不修改 `Report()`，也不扩大到其他轮询。


## 2026-12-05 生产 timeupdate Promise 链代码修复

### 确认的问题

文件：`app/frontend/src/services/htmlAudio.ts`

- `report('timeupdate')` 原先先对 Wails 返回的请求 Promise 创建一层 `.then()`（诊断模式）或 `.catch()`（普通模式）。
- `playbackTimeSyncTick()` 随后又对该派生 Promise 创建一层 `.finally()`。
- 因此每次 100ms tick 都会额外分配一层 Promise 及其回调；该分配完全发生在真实生产轮询路径上，与是否调用 `htmlAudioPlaybackEngine.Report()` 无关。
- 这是已从代码直接确认的冗余对象创建；它是明确的代码问题，但在没有后续内存结果前，不把它夸大为 Private Bytes 增长的唯一根因。

### 修复

- timeupdate 分支现在直接返回 Wails 原始请求 Promise，不再在 `report()` 内额外创建 `.then()`/`.catch()` 派生 Promise。
- `playbackTimeSyncTick()` 使用单个 `.then(success, failure)` 同时完成成功/失败计数、in-flight 计数归还和轮询锁释放。
- 非 timeupdate 事件仍保留原来的错误捕获行为。
- 修改提交：`e742809a25976e3b6702fe8bd4218f99b9ed55e7`。
- 项目实际依赖已从 `app/go.mod` 和 `app/frontend/package.json` 核对：Go Wails 与 `@wailsio/runtime` 均为 `3.1.0`，前述 Wails 3.1.0 源码追踪版本匹配。

### 验证状态

- 对应 CI run：`47467156766`（Desktop validation #5350）被随后提交的进度文档更新触发的 `concurrency.cancel-in-progress` 取消，不代表代码验证失败或通过。该代码提交需要由后续验证运行重新覆盖。


## 2026-12-05：定位到 Chromium Network 域逐请求保留记录，并绕开高频 HTTP binding

### 已定位的源码根因

这次没有重跑 A/B。通过对照 Wails 3.1.0 与 Chromium Blink 源码，找到与 100ms 轮询增长形状直接对应的保留路径：

1. Wails 3.1.0 的 `v3/pkg/application/request_cancellation_windows.go` 在主 WebView 初始化时执行 `Network.enable`，并长期订阅 `Network.requestWillBeSent`、`Network.loadingFinished`、`Network.loadingFailed`。正常请求完成后只清理 Wails 自己的 RequestTracker token；Network 域仍保持启用。
2. Chromium Blink 的 `InspectorNetworkAgent::WillSendRequestInternal()` 对每个被 Network 域观察到的请求调用 `NetworkResourcesData::ResourceCreated()`，创建 `blink::NetworkResourcesData::ResourceData` 并放入 `request_id_to_resource_data_map_`。
3. 请求结束的 `DidFinishLoading()` 会发出 `Network.loadingFinished`，但不会从这个 map 删除对应的 ResourceData。源码中清理整个记录集合的路径是 `InspectorNetworkAgent::disable()` 调用 `resources_data_->Clear()`，或主 frame 导航提交时的 `DidCommitLoad()` 调用 `Clear()`。Wails 的正常运行期没有主 frame 导航，也没有周期性关闭 Network 域。
4. `NetworkResourcesData::EnsureFreeSpace()` 只淘汰响应体/POST 内容，不淘汰 map 中的 ResourceData 条目数量。因此设置 `maxTotalBufferSize` 或 `maxResourceBufferSize` 不能解决逐请求记录累积。
5. Chromium 源码与公开复现记录相互印证：Chromium issue #44246 的原生 heap snapshot 发现持续增长对象就是 `blink::NetworkResourcesData::ResourceData`；直接 CDP 对照显示，开启 `Network.enable` 后记录随请求数增长，关闭后不再增长。报告约每个请求保留 4.7 KB，且 `Network.disable` 会清空记录。参见 https://github.com/microsoft/playwright/issues/44246。

### 与 My-LiveHub 实测数据的对应

- 真实 100ms 轮询约产生 600 次 HTTP Wails binding 请求/分钟。
- 之前 30 分钟 A 阶段约 17,910 次 timeupdate 调用，Renderer Private Bytes 增长 60.56 MB；按请求数折算约 3.4 KB/请求。
- Chromium 报告的约 4.7 KB/请求与 My-LiveHub 观察到的每请求增量处于同一量级。
- JS heap、Go HeapAlloc、DOM 节点和 listener 数没有出现对应的持续累积；这与保留对象位于 Blink native inspector NetworkResourcesData 的证据吻合。
- **根因定位：高频 timeupdate 通过 Wails HTTP binding 产生网络请求；Wails 为请求取消功能启用 Chromium Network 域，而 Blink 为每个请求保留 ResourceData，直到 Network.disable 或主 frame 导航。** 这不是 `htmlAudioPlaybackEngine.Report()` 的状态更新导致，也不是普通 Go/JS heap 对象未释放。

### 本次实现修复

- 生产 Windows WebView2 中，`htmlAudio.ts` 的 100ms timeupdate 改走 `window.chrome.webview.postMessage()` 原生 WebMessage 通道，不再为每个 tick 创建 Wails HTTP fetch 请求。
- `app/main.go` 的既有 `RawMessageHandler` 增加 HTMLAudio timeupdate 消息分发；仅接受 `main-window`、本机 Wails/localhost 同源消息、固定消息类型、非零 session 和非负时间值，再调用原有 `MusicService.ReportHTMLAudioEvent()`。播放状态更新逻辑保持不变。
- 其它低频媒体事件仍走原 Wails binding；非 WebView2 环境也自动回退到原 binding。
- memory-diagnostics 构建默认走生产原生 WebMessage 路径；测试脚本可显式切换 `http-binding`，用于与原 HTTP binding 做同 Renderer 对照。
- 新增 Go 单元测试覆盖原生消息字段校验、超长/非法消息拒绝及本机来源校验。
- 之前已修复的冗余 Promise 链提交 `e742809a25976e3b6702fe8bd4218f99b9ed55e7` 仍保留；本次修复针对的是 Chromium NetworkResourcesData 的逐请求 native 记录累积。

### 验证边界

- 当前定位依据是 Wails 3.1.0 实际启用 Network 域的源码、Chromium Blink 的 ResourceData 创建/清理源码，以及 Chromium 公开原生 heap snapshot 复现；它解释了为什么轮询关闭后 Private Bytes 增长斜率显著下降，而 JS/Go heap 不同步增长。
- 公开 Chromium 复现运行于 Chromium 159；My-LiveHub 的实际 WebView2 运行版本与其不完全相同。因此不能把公开报告的 4.7 KB 当作本项目精确常量，但 Blink 的逐请求记录创建和清理路径已在源码中确认。
- 本次生产实现绕开该高频 HTTP 请求路径，不再依赖 Network 域清理行为。没有重复 A/B；本次 CI 将验证 Go 测试、前端构建和 Windows Wails 构建。真实运行后的 Private Bytes 是否停止主要增长，仍需由后续真实使用结果确认。


## 2026-12-05 补充：HTTP POST 内容也被 Network inspector 复制并随 ResourceData 保留

继续核对 Chromium 的具体字段后，发现每个 timeupdate 请求不仅留下 ResourceData 元数据，还会留下请求体副本：

- Wails 的 `enableSession()` 发送 `Network.enable` 时参数是空结构体 `struct{}{}`。
- Chromium `InspectorNetworkAgent::enable()` 将未提供的 `maxPostDataSize` 默认设为 0。
- Chromium `WillSendRequestInternal()` 对每个带 body 的请求执行 `request.HttpBody()->DeepCopy()`，并把副本传给 `NetworkResourcesData::ResourceCreated()`，与 ResourceData 一起保留。
- `BuildObjectForResourceRequest()` 对 POST body 的序列化也使用这个默认值；`FormDataToString()` 只有在 max body size 非 0 且超限时才截断，所以默认 0 表示不限制 POST 数据长度。
- `DidFinishLoading()` 只发送 `Network.loadingFinished`，没有删除对应 ResourceData；`InspectorNetworkAgent::disable()` 才调用 `resources_data_->Clear()`。
- Wails 关闭请求取消功能时执行 `Fetch.disable`，没有执行 `Network.disable`。因此 100ms Wails binding 请求会持续积累 ResourceData 和 POST body 副本。

## 2026-12-05：原生 WebMessage 通道专项验证

- 首轮提交 `b0038db` 的 CI run `47469800017` 已全部成功：Formal client frontend and Go validation、Real provider and browser integration 均为 success。
- 首轮 CI 的 Wails Renderer 任务使用 memory-diagnostics 构建，按设计仍走 HTTP binding；它没有验证生产版的原生 WebMessage 路径。
- 本次增加两项针对性验证：Go 单测直接检查原生消息确实更新 HTMLAudio engine snapshot；Windows Wails 主 Renderer smoke 在结束 HTTP 诊断阶段后停止轮询，直接通过 `window.chrome.webview.postMessage` 发一条消息，并检查 Go engine 进入/返回计数恰好各增加一次。
- 这是一项传输功能 smoke，不采集内存斜率，不重复 A/B。


### 原生 WebMessage 专项验证结果

- CI run：`47470615790`，commit `5d65e134af2026d716c529eefcaf297781f3d916`，Desktop validation 全部成功。
- 实际 Wails 主 Renderer smoke 的原生消息前：`timeupdate_engine_entered=602`、`timeupdate_engine_returned=602`、`engine_in_flight=0`。
- 通过 `window.chrome.webview.postMessage()` 发出一条 `mylivehub:html-audio-timeupdate` 后：entered 从 602 增至 603，returned 从 602 增至 603，`engine_in_flight=0`，`engine_errors=0`。
- Go service binding wrapper 的 entered/returned 计数也从 606/606 增至 607/607，证明 RawMessageHandler 确实调用了原有 `MusicService.ReportHTMLAudioEvent()`，并且调用正常返回。
- 该验证确认：WebView2 原生消息 → Wails RawMessageHandler → MusicService → htmlAudioPlaybackEngine.Report 的链路真实可用；消息没有经过每 100ms 的 HTTP binding。
- 本次不是内存 A/B，不据此宣称 Private Bytes 已经下降；它验证的是修复后的生产传输链路可以正确更新 Go 播放状态。

## 2026-12-05：正式 JSON WebMessage 与旧 HTTP binding 五分钟同环境对照

### 测试条件

- 两次均在 Windows CI 启动真正的 My-LiveHub Wails 主窗口，只采集主音乐 Renderer，不启动独立歌词 Renderer。
- WebView2：Edge 158.0.4370.45；同一 3700 秒 PCM WAV fixture；100ms 轮询；每轮 300 秒，约 30 组进程采样。
- 两轮均使用正式 `htmlAudio.ts` 的 `report('timeupdate')` 和真实 `MusicService.ReportHTMLAudioEvent` → `htmlAudioPlaybackEngine.Report` 业务更新。区别仅为传输方式：原生 JSON WebMessage，或旧 Wails HTTP binding。
- 两轮均无请求错误，最终 in-flight 为 0；JS 强制 GC 后 heap 与 DOM 计数用于排除明显的 JS retained-object 增长。

### 原生 JSON WebMessage

- Workflow run：`47485943931`；commit：`d47a2c7e8b1898c5f1ac59a7ad4bcce9aa4cf1f6`；artifact：`15918672800`。
- 主 Renderer PID：`1720`；Private Bytes：`55.664 → 56.355 MB`，五分钟净增 `0.691 MB`，约 `0.138 MB/min`。
- 正式 JSON 消息发送约 `2,910` 次，Go 端全部接收并处理；发送失败、Go 错误均为 0，最终 in-flight 为 0。
- 强制 GC 后 JS heap：`4.237 → 4.806 MB`，增加约 `0.569 MB`；DOM nodes 始终为 591，listeners 为 178。

### 旧 Wails HTTP binding

- Workflow run：`47488905549`；commit：`bfc313b641d139abbbadee55d50e34552ae69edd`；artifact：`15920435127`。
- 主 Renderer PID：`3280`；Private Bytes：`55.262 → 68.262 MB`，五分钟净增 `13.000 MB`，约 `2.600 MB/min`。
- 真实 HTTP binding 调用 `2,903` 次，全部成功；另外有 2 条启动阶段原生消息。Go 端 timeupdate 计数与两种传输总数对账，错误为 0，最终 in-flight 为 0。
- 强制 GC 后 JS heap：`4.230 → 4.791 MB`，增加约 `0.561 MB`；DOM nodes 始终为 591，listeners 从 180 回到 178。

### 对照结论

- 旧 HTTP binding 的 Renderer Private Bytes 增量约为原生 JSON WebMessage 的 **18.8 倍**（13.000 / 0.691）。
- 两组 GC 后 JS heap 增量几乎相同（约 0.56 MB），DOM 节点没有累积；因此 13 MB 的额外增量不符合 JS 对象/DOM 持续保留的表现。
- **当前已通过真实同类业务路径的五分钟对照确认：主要增长由高频 Wails HTTP binding / Chromium Network 观察链路引入；切换到原生 JSON WebMessage 后，主要增长消失，仅观察到约 0.69 MB/5min 的小幅波动。**
- 该结果与 Wails v3.1.0 Windows 的源码行为一致：请求取消实现启用 `Network.enable` 和 `Fetch.enable`；Chromium Network inspector 为观察到的请求建立 `NetworkResourcesData::ResourceData` 记录，记录在 Network 域关闭或主 frame 导航时整体清理，而不是每个请求完成时立即从 map 移除。Wails 上游 Issue #6550 还记录了 `Network.requestWillBeSent` / `Fetch.requestPaused` 会把 POST body 重复带入 CDP 事件，增加额外复制开销。
- **修复方式已在 dev 生效：** 保留正式 JSON payload 和原有 Go 播放状态更新逻辑，只把 100ms timeupdate 从 Wails HTTP binding 改为 WebView2 原生 `postMessage`。其它低频事件不变。
- 边界：这两轮是分别启动的 CI 进程，不是同一个 PID 内的 A/B/A；五分钟数据足以显示差异，但不能把原生通道的 0.69 MB 解释为严格零增长。后续正常 CI 应继续验证生产原生路径，而不是把旧 HTTP binding 当作默认路径运行。



## 2026-12-05 执行调整：只运行 A 阶段

用户明确要求停止追踪 B 阶段，只分析歌词轮询开启的 A 阶段。Windows Wails 真实 Renderer 内存测试已调整为 A-only：新增 `full-lyrics-overlay-poll-on` 模式，连续运行 300 秒；`phaseB=0`、`phaseA2=0`，不关闭歌词轮询、不运行 B 阶段。主窗口保持正式 HTMLAudio JSON `postMessage` 播放链路，歌词窗口保持真实 100ms `GetCachedPlaybackStatus()` Wails binding 轮询。继续采集 Renderer PID 清单、Windows Private Bytes / Working Set、主窗口与歌词窗口诊断计数、JS heap 与 Chromium memory-infra trace。验收要求轮询计数持续增长、请求全部 settle、in-flight 归零且音频持续播放。本次仅调整诊断流程，不修改生产轮询实现；先取得 A 阶段分层证据，再按证据修复。

## 2026-12-05 A-only 5-minute run: passed

- Workflow: [#5393](https://github.com/dongguo4812/My-LiveHub/actions/runs/47501149951)
- Commit: `716673c2a3b1776700ef1cd32aac80b2fdb80b22`
- Artifact: `my-livehub-wails-main-renderer-memory` (artifact ID `15924758549`)
- A phase ran for 300 seconds; 30 diagnostic samples and 31 process-memory samples per tracked process. No B phase was run.
- Both real renderer processes showed Private Bytes growth during A:
  - Main Renderer PID 3932: 50.93 MiB → 64.32 MiB (+13.39 MiB).
  - Lyrics overlay Renderer PID 6488: 39.36 MiB → 55.20 MiB (+15.84 MiB).
- Lyrics overlay polling was active for the whole phase: 2,907 calls started, 2,907 resolved, 0 rejected, peak in-flight 1, final in-flight 0.
- Main HTMLAudio native JSON `postMessage`: 2,922 reports/messages, 0 message failures. Go diagnostic counters reconciled 2,922 entered/returned, 0 errors, 0 in-flight, peak 1.
- Main Renderer forced-GC JS heap: 4.86 MB → 5.06 MB (+0.20 MB). DOM nodes stayed at 545 and JS event listeners at 154.
- Chromium memory-infra trace completed with 279 events and no data loss. The trace contained detailed renderer dump events for PID 3932; PID 6488 is represented by process Private Bytes samples but was not included in the detailed memory dump.
- Conclusion: the A-stage Private Bytes increase is reproducible in both renderers while JS retained-heap growth in the main Renderer remains small. Polling requests are draining and do not overlap. This run does **not** prove that the underlying native allocations are a leak or identify their allocating subsystem; the next investigation must inspect the detailed PID 3932 memory dump and add equivalent target-scoped memory-infra capture for the lyrics overlay Renderer PID 6488. Do not mark the memory-growth issue as fixed.
- The previous CI failure was a test-harness omission: A-only mode did not attach overlay diagnostics to each sample. The sampling condition was fixed in this commit, and the complete workflow passed.


## 2026-12-05 A-only：分别隔离两个页面的 Wails binding 轮询

### 测试目的与控制变量

此前 A-only 运行已确认两条 Renderer 同时增长，但无法区分页面轮询是否各自导致增长。本轮不修改生产轮询行为，只增加诊断开关，分别在独立 Windows CI 进程中关闭一条轮询，另一条保持开启。两轮均持续 300 秒、正式 JSON WebView2 `postMessage` 播放、无 B 阶段。

### 仅关闭歌词窗口 100ms binding 轮询

- Workflow run：[#5407](https://github.com/dongguo4812/My-LiveHub/actions/runs/47504226464)；commit：`e9200648019d3c38e4dd1da07292fd1e0136351a`；artifact：`15926600333`。
- 歌词窗口轮询关闭并保持关闭：`poll_calls_started=5`（仅初始化请求），`timer_active=false`，`poll_in_flight=0)。
- 主窗口 1.5 秒音乐页刷新保持开启：`refresh_calls=1 → 195)，`timer_active=true)。
- 主 Renderer PID 5416：`59.70 → 64.58 MiB`，净增 `+4.88 MiB`。
- 歌词 Renderer PID 6484：`38.88 → 33.21 MiB`，净变化 `-5.66 MiB`。
- 300 秒、30 个诊断样本；正式播放与主窗口轮询继续运行。

### 仅关闭主窗口音乐页 1.5 秒 binding 轮询

- Workflow run：[#5408](https://github.com/dongguo4812/My-LiveHub/actions/runs/47505065820)；commit：`fd69cf74c642819379df5b92f983187f3bea49da`；artifact：`15927070651`。
- 主窗口音乐页轮询关闭并保持关闭：`refresh_calls=1 → 1)，`timer_active=false)。
- 歌词窗口 100ms 轮询保持开启：`2,908 → 2,908` 次请求均成功，0 rejected，in-flight 0，peak 1，`timer_active=true)。
- 主 Renderer PID 7528：`59.11 → 60.81 MiB`，净增 `+1.70 MiB`。
- 歌词 Renderer PID 7740：`41.88 → 58.16 MiB`，净增 `+16.28 MiB`。
- 主 Renderer 强制 GC 后 JS heap：`4.635 → 4.717 MiB`（约 +0.082 MiB）；DOM nodes 始终 545，listeners 始终 154。

### 当前因果判断

- **歌词窗口 100ms 的 `GetCachedPlaybackStatus()` Wails binding 轮询会导致明显的 Renderer 原生内存增长。** 保持它开启时歌词 Renderer 增长 +16.28 MiB；关闭它时，在主窗口轮询仍开启的情况下，歌词 Renderer 反而下降 5.66 MiB。
- **主窗口音乐页 1.5 秒刷新链的因果关系尚未单独确认。** 关闭它后端点 Private Bytes 净增 +1.70 MiB，但 10 秒进程采样中主 Renderer 仍从中段约 50.4 MiB 上升到约 66.5 MiB，最后一个样本回落到 60.81 MiB；因此不能只看首尾差就判定它解释了原先 +13.39 MiB 的增长。保持它开启、关闭歌词轮询时主 Renderer 首尾净增 +4.88 MiB。当前只能说它可能增加请求开销，尚不能认定它是主 Renderer 持续增长的主因。
- 两条请求都正常 settle、无并发堆积；主 Renderer 强制 GC 后 JS heap 仅增加约 0.08 MiB，DOM 计数不变。因此当前证据指向 binding 请求处理链产生/保留的原生资源，而不是未释放的 JS 对象或 DOM 节点。
- **结论：歌词窗口 100ms binding 轮询与歌词 Renderer 的持续 Private Bytes 增长存在明确关联；主窗口 1.5 秒 binding 刷新链尚未证明是主 Renderer 增长的根因。** 主 Renderer 在该轮询关闭后仍有明显的中段 Private Bytes 上升，必须继续查找主窗口的其它原生分配来源。该隔离结果尚未定位到具体 native allocation，也不等于修复完成。
- 下一步只追踪 binding 请求从前端调用、Wails runtime、WebView2 Network/Fetch 到响应释放的资源生命周期；先定位具体保留对象/分配类别，再修改实现。不要重复 A-on/A-off 内存验证，除非针对根因修复需要回归。


### Wails / Chromium 请求记录生命周期的源码线索（待同版本原生堆证据确认）

- 项目使用 Wails `v3.1.0`。上游 Windows `windowsRequestCancellation.enableSession()` 在每个 WebView 会话启用 `Network.enable` 和 `Fetch.enable`，并订阅 `Network.requestWillBeSent`、`Network.loadingFinished`、`Network.loadingFailed`、`Fetch.requestPaused`。
- `Network.loadingFinished/Failed` 到达时，Wails 调用 `RequestTracker.Cancel()`，释放 Go 请求 context；这并不等于删除 Chromium Network 域内部的请求记录。
- 上游 `windowsRequestCancellation.close()` 调用 `Fetch.disable`，但没有调用 `Network.disable`。因此长生命周期 WebView 会一直保持 Network 域启用。
- Chromium 上游问题 [#44246](https://github.com/microsoft/playwright/issues/44246) 的原生堆快照报告：Network 域开启时，完成请求的 `blink::NetworkResourcesData::ResourceData` 记录可在主 frame 不导航的情况下持续累积；关闭 Network 后，同一负载不再保留这些记录。该报告验证的 Chromium 是 159，而本项目 CI 的 Edge WebView2 是 158.0.4370.45，所以这目前是高度吻合的上游机制线索，不把它冒充为本项目同版本的直接堆证据。
- Wails 上游 [#6550](https://github.com/wailsapp/wails/issues/6550) 还记录 Windows 请求取消机制中 `Fetch.requestPaused` 与 `Network.requestWillBeSent` 事件会携带 POST body，可能在 CDP 事件传递和 JSON 解析时产生重复复制。当前轮询 payload 较小，优先怀疑的是请求记录长期保留，而不是单次 body 复制。
- 下一步需针对 Edge 158 的 Renderer 原生分配记录做验证，确认 `ResourceData` / Network inspector 记录是否就是本项目中增长的对象；在确认前不直接改 Wails 内部生命周期，也不把主窗口 1.5 秒轮询判定为根因。


## 2026-12-05：Edge 158 原生堆直接确认 NetworkResourcesData 记录累积

### 原始 trace 对照

从 #5407 / #5408 两个已完成的 300 秒 A-only artifact 中重新解析了 Chromium memory-infra periodic_interval 事件。两份 trace 都包含两个 Renderer 的详细 allocator dump；WebView2 版本均为 Edge 158.0.4370.45。按 Windows 进程命令行的 --renderer-client-id 对照页面目标，client 7 为歌词 Renderer，client 5 为主 Renderer。

| 页面 / 变量 | 300 秒轮询调用 | blink::NetworkResourcesData::ResourceData 数量 | 结果 |
|---|---:|---:|---|
| 歌词 Renderer，#5407（歌词轮询关闭） | 仅 5 次初始化调用，timer 关闭 | 27 → 27 | 不增长 |
| 歌词 Renderer，#5408（歌词轮询开启） | 2,908 次全部 resolved，0 rejected，in-flight 0 | 26 → 3,026（+3,000） | 每次请求约对应一个新记录 |
| 主 Renderer，#5407（1.5 秒刷新开启） | refresh_calls 1 → 195 | 57 → 1,517（+1,460） | 明显增长 |
| 主 Renderer，#5408（1.5 秒刷新关闭） | refresh_calls 1 → 1 | 57 → 317（+260） | 仍有其它请求来源 |

附加字节统计：歌词 Renderer 在 #5408 的 ResourceData 对象分配大小从 7,696 bytes 增至 895,696 bytes（+888,000 bytes）；#5407 则保持 7,992 bytes。主 Renderer 在 #5407 增加 432,160 bytes，在 #5408 增加 76,960 bytes。主窗口两次测试的 ResourceData 增量相差 1,200 个，接近 195 次 MusicView 刷新所触发的多条 binding 调用总量；这说明 1.5 秒刷新链也会贡献 Network 记录，但不能解释主 Renderer 剩余的 260 个记录或全部 Private Bytes 波动。

### 记录为什么在请求完成后仍然存在

Chromium Blink NetworkResourcesData 源码给出了对象保留路径：

1. ResourceCreated() 为每个请求 MakeGarbageCollected<ResourceData>()，并将对象放入 request_id_to_resource_data_map_。
2. NetworkResourcesData::Trace() 会 trace 整个 map，因此其中的 ResourceData 是被 NetworkResourcesData 强引用的 Oilpan 对象，不会因为请求 Promise 已完成或普通 JS GC 而释放。
3. InspectorNetworkAgent::DidFinishLoading() 会读取记录、处理响应内容并发送 loadingFinished，但不会从 map 删除该请求记录。
4. 该 map 在 InspectorNetworkAgent::disable() 中通过 resources_data_->Clear() 清空；顶层 frame 导航时也会调用 Clear(preserved_loader_id)。

源码：
- [network_resources_data.cc：ResourceCreated / Trace / Clear](https://chromium.googlesource.com/chromium/src/+/refs/heads/main/third_party/blink/renderer/core/inspector/network_resources_data.cc)
- [inspector_network_agent.cc：DidFinishLoading / Network.disable / DidCommitLoad](https://chromium.googlesource.com/chromium/src/+/a1e88003b410ca2c3927e17be60a97ed8fedefab/third_party/blink/renderer/core/inspector/inspector_network_agent.cc)
- [Wails v3.1.0 request_cancellation_windows.go](https://github.com/wailsapp/wails/blob/v3.1.0/v3/pkg/application/request_cancellation_windows.go)

Wails Windows 请求取消会长期启用 Network.enable / Fetch.enable，请求完成时收到 Network.loadingFinished/Failed 后只取消 Go request context；关闭 session 时只调用 Fetch.disable，没有调用 Network.disable。因此 Chromium Network agent 的请求记录 map 没有随单次请求完成而清空，也没有在窗口生命周期内被整体清理。

### 已确认的结论与边界

- **歌词 Renderer 的根因路径已由 Edge 158 原生堆证实：** 高频 Wails HTTP binding 请求使 Blink NetworkResourcesData::ResourceData 记录持续增加；请求已全部完成、in-flight 为 0，记录仍留在 Network agent 的 map 中。
- **主 Renderer 的 1.5 秒 MusicView binding 刷新也会产生同类记录。** 两组隔离结果显示开启时比关闭时多约 1,200 个 ResourceData；但关闭刷新后仍增加 260 个，主 Renderer 其它请求来源和 Private Bytes 中段波动仍需单独定位。
- 这不是 JS Promise 没有 settle，也不是 Go request context 没有取消；两侧请求均正常完成。问题在 Chromium Network inspector 对请求元数据的保留生命周期与 Wails 长期启用 Network 域的组合。
- 单纯调低 Network buffer size 不能解决对象数量问题：Chromium 的资源内容预算与 request_id_to_resource_data_map_ 的记录生命周期是两套机制。
- **尚未修改生产代码。** 不能直接在有请求进行时随意 Network.disable，因为 Wails 依赖 Network.loadingFinished/Failed 事件完成 Go 请求取消；下一步先核对 Wails 的 requestId / in-flight 生命周期，设计在不丢失完成事件的前提下安全清空 Network 记录的最小改法，再做针对性验证。

## 2026-12-05 补充：Edge 158 原生对象复核与 Wails 请求生命周期

### CI #5417：ResourceData 计数复核

- Run：[#5417](https://github.com/dongguo4812/My-LiveHub/actions/runs/47509123101)，结论 success。
- Artifact：`15928575934`（`renderer-memory-run-5417.zip`）。
- 仍是 A-only：MusicView 1.5 秒轮询关闭，歌词窗口 100ms binding 轮询开启；歌词轮询约 2,906 次，全部完成，in-flight 为 0；MusicView 的 refresh_calls 保持 1，timer 未运行。
- Edge 158 memory-infra trace 中，按进程命令行的 `--renderer-client-id` 对照：
  - 歌词 Renderer PID 5500（client-id 6）：`ResourceData` 25 → 3,025，增加 **3,000**；对象分配大小 7,400 → 895,400 bytes，增加 888,000 bytes。
  - 主 Renderer PID 6452（client-id 5）：`ResourceData` 55 → 315，增加 **260**；对象分配大小 16,280 → 93,240 bytes，增加 76,960 bytes。
  - 两个 Renderer 的 `NetworkResourcesData` owner 对象数都保持 4；增长的是其内部 `ResourceData` 记录，而不是 NetworkResourcesData owner 不断创建。
- 这再次证明：主窗口关闭 MusicView 1.5 秒轮询后，仍有 +260 条记录；歌词窗口的 +3,000 条与 100ms binding 轮询对应。ResourceData 对象分配大小只是该对象类别的大小，不等于 Private Bytes 总增量。

### Wails RequestTracker 与 Chromium ResourceData 是两套生命周期

Wails v3.1.0 Windows 请求取消路径：

1. `Fetch.requestPaused` 到达后，Wails 读取事件中的 `NetworkID`，调用 `RequestTracker.Start`，并把请求 token 写入请求头。
2. `Network.loadingFinished` / `Network.loadingFailed` 到达后，Wails 按 Network ID 调用 `RequestTracker.Cancel`；请求 handler 的 `Request.Close`、keepalive 结束/失败以及 worker session detach 也有各自的清理路径。
3. 这些操作清理的是 Go 请求 context / RequestTracker 项，不会删除 Blink `NetworkResourcesData` 中已经完成请求的 `ResourceData` 记录。

Chromium 的 `NetworkResourcesData` 以 request ID 为键保存 `ResourceData`。记录包含 request/loader/frame ID、请求 URL、资源类型、状态码、MIME/编码等元数据。其 `EvictContent()` 只清理内容缓冲、post data 等负载，不删除 map 中的记录；`Clear()` 才会清空请求 ID 队列和记录 map。可对照：

- [Chromium network_resources_data.h](https://github.com/chromium/chromium/blob/main/third_party/blink/renderer/core/inspector/network_resources_data.h)
- [Chromium network_resources_data.cc](https://github.com/chromium/chromium/blob/main/third_party/blink/renderer/core/inspector/network_resources_data.cc)
- [Wails v3.1.0 request_cancellation_windows.go](https://github.com/wailsapp/wails/blob/v3.1.0/v3/pkg/application/request_cancellation_windows.go)

### 为什么不直接周期性 Network.disable / enable

`Network.disable` 确实会清空 NetworkResourcesData，但 Wails 的 `Fetch.requestPaused.networkId` 是可选字段：只有对应的 `Network.requestWillBeSent` 已经发出时才有值。Network 域关闭期间到来的请求可能没有 Network ID，Wails 就无法按原路径建立 RequestTracker token；同时，禁用期间也可能错过 loadingFinished / loadingFailed 完成事件。

因此，直接在运行中 disable/enable 不能保证请求取消链完整。要安全重置，必须在 Network 请求开始前暂停新 binding 请求、排队并恢复请求，同时覆盖 worker session；这不是一个安全的单行补丁。当前不改 Wails 请求取消机制，也不在运行中重置 Network 域。

**最小安全修复方向：**停止高频 HTTP binding 轮询，改用定向 `WebviewWindow.ExecJS` 和现有 WebView2 原生 `postMessage` 通道推送状态。不要用广播式事件替代定向窗口更新。已经积累的记录随 Renderer/应用重建释放；修复后不再持续产生同类记录。

### CI #5418：主 Renderer 全局轮询隔离结果

- Run：[#5418](https://github.com/dongguo4812/My-LiveHub/actions/runs/47510131501)，结论 success。
- Artifact：`15929196282`（`renderer-memory-run-5418.zip`）。
- 条件：MusicView 1.5 秒轮询关闭；App.vue 的 3 秒 core status 与 10 秒 heartbeat 定时器关闭；歌词窗口 100ms binding 轮询继续开启。
- App 诊断在停止时、首样本和末样本均为 `core_status_calls=1`、`heartbeat_calls=1`，两个 timer 均为 inactive，5 分钟内计数没有增加。
- Renderer 原生对象计数：
  - 主 Renderer PID 2088（`--renderer-client-id=5`）：`ResourceData` 57 → 87，增加 **30**；对象分配大小增加 8,880 bytes。
  - 歌词 Renderer PID 1408（`--renderer-client-id=7`）：`ResourceData` 26 → 3,026，增加 **3,000**；对象分配大小增加 888,000 bytes。
  - 两个 Renderer 的 `NetworkResourcesData` owner 对象数仍均为 4。
- 对比 #5417：主 Renderer 在 App 全局轮询开启时为 55 → 315（+260）；#5418 关闭两组 App 定时器后为 57 → 87（+30）。两轮增量相差 **230 条**，与每 3 秒两次 core binding（约 200 次/5 分钟）及每 10 秒一次 heartbeat（约 30 次/5 分钟）的请求量吻合。
- 因此，App.vue 两组全局 binding 定时器是主 Renderer 剩余 +260 条中的明确来源，合计解释约 230 条；剩余约 30 条属于启动/其它一次性请求或低频请求，当前没有证据表明它们仍在持续定时累积。
- 主 Renderer Private Bytes 本轮首末为 58.05 → 56.00 MiB，曲线范围约 48.88–59.50 MiB；不以首末差值宣称所有原生内存波动都已消失。强制 GC 后 JS heap 约 4.86 → 4.90 MiB，DOM 节点数 545、监听器数 154 保持不变。
- 歌词窗口 100ms 轮询约 2,909 次，全部完成、in-flight 归零；歌词 Renderer 的 ResourceData 仍增加 3,000 条。这是独立、持续的增长源。

**当前已确认的轮询来源：**
1. 歌词 Renderer：100ms `GetCachedPlaybackStatus()` binding，约 +3,000 条 / 5 分钟。
2. 主 Renderer：MusicView 1.5 秒刷新链，单独开启时会产生约 +1,200 条 / 5 分钟（此前 #5407/#5408 隔离结果）。
3. 主 Renderer：App.vue 的 3 秒 core status（两次 binding）与 10 秒 heartbeat，合计约 +230 条 / 5 分钟（#5417/#5418 对照确认）。

本轮只增加诊断开关和测试隔离能力，没有改变生产轮询行为。


## 2026-12-05：CI #5418 主 Renderer 全局轮询隔离结果补录

- Workflow：[ #5418 ](https://github.com/dongguo4812/My-LiveHub/actions/runs/47510131501)，success；artifact：`15929196282`。
- A-only 300 秒；关闭 MusicView 1.5 秒轮询、App.vue 3 秒 CoreService 轮询和 10 秒 heartbeat；歌词 100ms binding 轮询保持开启。
- App 诊断首末均为 `core_status_calls=1`、`heartbeat_calls=1`，两个 timer 均为 inactive，证明全局定时调用已停止。
- Edge 158 ResourceData：
  - 主 Renderer PID 2088：57 → 87（+30），分配大小 +8,880 bytes。
  - 歌词 Renderer PID 1408：26 → 3,026（+3,000），分配大小 +888,000 bytes。
  - 两个 NetworkResourcesData owner 数量均为 4。
- Private Bytes：歌词 Renderer 39.36 → 55.30 MiB；主 Renderer 首尾 58.05 → 56.00 MiB，但前 5 点均值 50.78 MiB、后 5 点均值 58.73 MiB，仍存在中段上升趋势。
- 结论：App.vue 两组全局 binding 定时器解释了主 Renderer 大部分 ResourceData 增量；歌词窗口 100ms binding 是独立且明确的增长来源。

## 2026-12-05：歌词窗口改为定向原生 JSON 推送，A-only 5 分钟回归通过

- Workflow：[#5420](https://github.com/dongguo4812/My-LiveHub/actions/runs/47512854380)；commit：`ad0c14bd0ebd5e52cef42bba53ab5c4229254098`；artifact：`15929503446`（`renderer-memory-run-5420.zip`）。
- 300 秒 A-only，30 个诊断样本；正式 HTMLAudio JSON WebView2 `postMessage` 播放。MusicView 与 App.vue 全局 binding 定时器关闭。
- 歌词窗口不再每 100ms 调用 `GetCachedPlaybackStatus()`；只在窗口挂载时请求一次初始快照，之后由 Go 使用目标歌词窗口的 `WebviewWindow.ExecJS` 定向发送 JSON payload，前端通过 `mylivehub:lyrics-playback` 事件接收。
- 歌词 Renderer PID 5792：`ResourceData` 24 → 24（**+0**），对象分配大小 7,104 → 7,104 bytes（**+0**）；`NetworkResourcesData` owner 数量始终为 4。
- 主 Renderer PID 1028：`ResourceData` 58 → 88（+30），对象分配大小 +8,880 bytes；歌词窗口不再出现原先每 5 分钟约 +3,000 条记录。
- 歌词窗口诊断：`GetCachedPlaybackStatus` 仅 1 次，1 次 resolved、0 rejected、in-flight 0，timer inactive；原生 JSON 消息接收数 6 → **2,909**。
- 歌词 Renderer Private Bytes：38.76 → 40.96 MiB（首尾 +2.20 MiB）；前 5 点均值 36.30 MiB，后 5 点均值 39.69 MiB（+3.39 MiB）。对比 #5418 的 39.36 → 55.30 MiB（+15.94 MiB）和前 5 / 后 5 均值约 +14.41 MiB，增长大幅下降；不能把剩余波动描述为严格零增长。
- 主 Renderer Private Bytes：58.51 → 57.20 MiB（首尾 -1.31 MiB），但前 5 点均值 51.87 MiB、后 5 点均值 60.04 MiB（+8.17 MiB），说明主 Renderer 仍有独立的内存增长趋势，需要继续调查。
- Chromium memory-infra trace 成功完成，352 个事件；ResourceData 记录数量与歌词窗口 100ms binding 已停止的诊断相互印证。
- **阶段结论：歌词窗口高频 Wails HTTP binding 引起的 Chromium ResourceData 累积已解决。** 这是对歌词窗口这一条链路的修复确认，不代表主 Renderer 的剩余 Private Bytes 增长已解决。
- 后续按用户要求进入第二阶段：仅在此修复结果确认后，逐条将其它已确认的高频 binding 轮询改为原生 JSON 推送，并为每条链路做针对性验证；不得一次性扩大改造范围。
- 浏览器回归脚本已同步改为主动派发 `mylivehub:lyrics-playback` JSON 快照，验证播放进度、切歌取消、错误重试和空歌词行为，同时断言初始播放状态 binding 只调用一次。


## 2026-12-05：歌词与主窗口已确认高频 binding 链路全部改为原生 JSON（CI #5424）

- Workflow：[ #5424 ](https://github.com/dongguo4812/My-LiveHub/actions/runs/47515630420)，**success**；commit：`dab025c8544ae9aae0e271ebeef2cb63a66ffab8`；artifact：`15931576125`（`renderer-memory-run-5424.zip`）。
- 300 秒 A-only，30 个样本，正式 HTMLAudio JSON WebView2 `postMessage` 播放。没有运行 B 阶段。
- 本轮覆盖此前 A 阶段确认的全部高频 binding 链路：
  - 歌词窗口 100ms：移除周期性 `GetCachedPlaybackStatus()` binding，只保留一次初始化快照；后续由 Go 定向 `ExecJS` 发送 `mylivehub:lyrics-playback` JSON。
  - MusicView 1.5 秒：移除周期性 binding 链，Go 端生成完整快照并通过 `mylivehub:music-view-snapshot` 定向推送 JSON。
  - App.vue CoreService 3 秒：移除定时 binding，改为 CoreService 状态变化时推送 `mylivehub:core-status` JSON。
  - App.vue heartbeat 10 秒：保留心跳节奏，但改为 WebView2 原生 `postMessage` JSON，不再调用 Wails binding。
- 前端诊断首末：
  - 歌词窗口：binding 初始化调用 1 次、resolved 1、rejected 0、in-flight 0、timer inactive；原生 JSON 接收数 6 → **2,908**。
  - MusicView：初始化快照调用 1 次、timer inactive、native updates active；原生 JSON 接收数 2 → **196**。
  - App.vue：CoreService binding 调用保持 1 次，core status timer inactive；heartbeat 原生 JSON 发送数 1 → **30**，heartbeat timer active。
  - 正式 HTMLAudio 播放 300 秒，原生 timeupdate JSON 发送 2,915 次，失败 0；前端 timeupdate binding 调用 0，in-flight 0。
- Edge 158 `ResourceData`：
  - 歌词 Renderer PID 6172：24 → 24，**+0**；分配大小 7,104 → 7,104 bytes，**+0**；owner 数量保持 4。
  - 主 Renderer PID 9092：51 → 81，+30；分配大小 +8,880 bytes；owner 数量保持 4。
  - 因此高频轮询造成的持续请求记录累积已停止；主 Renderer 的 +30 是本轮其余请求记录增量，不能归因于已移除的轮询。
- Windows Private Bytes 采样（31 点）：
  - 歌词 Renderer PID 6172：38.78 → 41.38 MiB；前 5 点均值 36.07 MiB，后 5 点均值 39.68 MiB。
  - 主 Renderer PID 9092：65.97 → 64.11 MiB；前 5 点均值 60.45 MiB，后 5 点均值 66.99 MiB；首尾下降，但后段均值仍高于前段。
  - Chromium process private footprint 首末：歌词 Renderer 39.02 → 41.38 MiB（+2.36 MiB）；主 Renderer 68.26 → 70.32 MiB（+2.06 MiB）。
- 主 Renderer 强制 GC 后 JS heap：5.02 → 5.40 MiB（约 +0.36 MiB）；DOM Nodes 554 → 553，JS listeners 157 → 157。主 Renderer 的 DOM/listener 数量没有持续增长。
- 初步 allocator 差值（memory-infra trace 279 events）：
  - 歌词 Renderer：V8 old-space `allocated_objects_size` +3,188,880 bytes；Blink GC heap `allocated_objects_size` +2,420,440 bytes；`blink_objects/Node` +252、`LayoutObject` +263。当前测试尚未对歌词 Renderer 执行强制 GC，不能把这些计数直接判定为 retained leak。
  - 主 Renderer：`media/webmediaplayer/data_source/player_0x0` +1,736,704 bytes；PartitionAlloc buffer allocated objects +2,455,312 bytes；Blink GC heap committed size +4,587,520 bytes，但其 allocated objects size 仅 +143,776 bytes。当前证据显示有媒体数据缓冲和 GC heap page growth，需要结合歌词 Renderer 强制 GC 后数据继续区分缓存、待回收对象和真正 retained 对象。
- **阶段结论：** 已确认的 A 阶段高频 Wails binding 请求链路已全部移除，Chromium `ResourceData` 的持续累积问题已解决。Private Bytes 仍有约 2 MiB 的首末变化和更明显的短期波动，尚不能宣称所有原生内存增长均已解决。
- 后续针对性诊断已由 CI #5425 完成：在歌词 Renderer 上执行 `HeapProfiler.collectGarbage`，同时采集其 GC 前后 JS heap、DOM Nodes、listeners，并在两窗口 GC 后请求 memory-infra dump；详细结果见下节。该诊断不改变生产行为。
- 补充说明：#5420 的 5 分钟 memory 子任务本身成功，但该次 workflow 整体因浏览器回归脚本仍假设旧轮询而失败；#5421 更新脚本为主动派发原生 JSON 快照后，完整 workflow success。#5424 再次验证了本节所列的全部 A 阶段原生消息改造。


## 2026-12-05：歌词 Renderer 强制 GC 后的 retained-heap 对照（CI #5425）

- Workflow：[ #5425 ](https://github.com/dongguo4812/My-LiveHub/actions/runs/47517090066)，**success**；commit：`bc75066959d3b73b9a7273614b34981b8db06532`；artifact：`15931781871`（`renderer-memory-run-5425.zip`）。
- 300 秒 A-only，30 个样本。此轮在请求 memory-infra dump 前，分别对主 Renderer 和歌词 Renderer 执行 `HeapProfiler.collectGarbage`，并记录两边 GC 前后 heap、DOM counters 和 Performance metrics。
- Edge 158 `ResourceData` 与 #5424 一致：
  - 歌词 Renderer PID 1504：24 → 24，+0；7,104 → 7,104 bytes；owner 数量 4。
  - 主 Renderer PID 8544：51 → 81，+30；+8,880 bytes；owner 数量 4。
- 歌词 Renderer（PID 1504）：
  - GC 前 heap：3,370,920 → 7,437,724 bytes；GC 后 heap：2,704,244 → 3,102,248 bytes，GC 后净增 **398,004 bytes（约 0.38 MiB）**。
  - DOM Nodes：79 → 79；JS listeners：27 → 27；DetachedScriptStates：0。
  - Chromium private footprint：40.06 → 39.27 MiB，反而下降约 0.79 MiB。
  - Blink GC allocated objects size 仅 +71,176 bytes；V8 old-space allocated objects size +161,732 bytes。
  - **结论：** #5424 中看到的 V8 old-space +3.04 MiB、Blink GC +2.31 MiB 和 Node/LayoutObject 数量增长，绝大部分在强制 GC 后消失；不是持续 retained 的 JS/DOM 泄漏。原生 JSON 消息推送没有造成持续 DOM/listener 增长。
- 主 Renderer（PID 8544）：
  - GC 后 JS heap：4,992,800 → 5,423,700 bytes，约 +0.41 MiB；DOM Nodes：553 → 554；JS listeners：157 → 157。
  - V8 old-space allocated objects size **下降 79,148 bytes**；Blink GC allocated objects size 仅 +14,536 bytes，没有对应的 JS retained-heap 持续增长。
  - Chromium private footprint：58.03 → 60.81 MiB，增加约 2.78 MiB。
  - allocator 直接定位到 `media/webmediaplayer/data_source/player_0x0` 增加 **1,736,704 bytes**，以及 `partition_alloc/partitions/buffer` allocated objects 增加 **2,675,430 bytes**。这与 HTMLAudio 媒体数据缓冲路径一致，不是 Wails binding 请求记录。
  - `parkable_images` 的 on-disk footprint 增加约 1.90 MiB，但 GC 后 `unparked_size` 为 0，不应计入 Renderer 常驻内存泄漏。
- Windows Private Bytes 采样仍有波动：歌词 Renderer PID 1504 为 40.88 → 39.01 MiB（前 5 点均值 38.31、后 5 点 41.83）；主 Renderer PID 8544 为 60.18 → 64.07 MiB（前 5 点均值 55.94、后 5 点 64.38）。应以强制 GC 后的 heap 和 memory-infra allocator 路径判断 retained 对象，不能只凭短时 Private Bytes 均值认定泄漏。
- **阶段结论：** 歌词 100ms binding 轮询引起的 `ResourceData` 累积已解决；歌词 Renderer 的 V8/Blink 增量经 GC 后基本回收，DOM/listener 稳定。主 Renderer 剩余的主要增量落在 Chromium HTMLAudio `media/webmediaplayer/data_source` 和 PartitionAlloc buffer 路径，和此前的高频 binding 轮询不是同一问题。
- 尚未把媒体缓冲增量判定为泄漏：当前证据定位了分配路径，但还没有通过“播放中 vs 暂停”对照确认它是否会有界增长。若继续追查主 Renderer Private Bytes，下一项只需针对媒体数据源缓冲做这一项对照，不再重复已通过的 binding/ResourceData 测试。
