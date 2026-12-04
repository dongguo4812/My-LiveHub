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

## 2026-12-04 — Layered isolation test implementation

The two 100 ms polling paths have now been **restored on `dev`**:
- Main Renderer `ReportHTMLAudioEvent("timeupdate")`: restored in commit `a8e90b5`.
- Lyrics Renderer `GetCachedPlaybackStatus()`: restored in commit `32e5e24`.

The diagnostic branch `diagnostics/renderer-polling-memory-v2` adds tests for the three proposed layers without changing production playback code:

### 1. JavaScript timer/object/closure retention

- The browser soak now compares `web-audio` (no timer), `web-audio-with-timer` (per-tick payload/Promise/closure only), and `web-audio-with-bridge` (the same timer plus a cross-process HTTP/JSON request/ack round trip). This separates JS temporary allocation from serialized transport overhead.
- The WebView2 149 harness adds a 90-second 100 ms timer test. Each tick allocates a fresh payload object and Promise resolver, posts it to the host process, and receives an acknowledgement.
- JS heap is force-collected and sampled during the run and after stopping the timer. Request counters verify that every sent message is acknowledged and no request remains pending.
- Interpretation: a stable post-GC JS heap and zero retained pending requests argue against a JS object/closure retention leak in this isolated polling pattern. This does not alone prove the production app has no other retained references.

### 2. Frontend/backend serialization and request lifecycle

- A Go test measures `ReportHTMLAudioEvent` direct allocations using `testing.AllocsPerRun`.
- The same test measures JSON encode/decode plus the Go report call as a serialization-cost proxy.
- The WebView2 harness measures a cross-process `chrome.webview.postMessage` request/ack round trip with the production-shaped fields (`session_id`, `event`, `position_ms`, `duration_ms`, `message`). It records sent, received, acknowledged, failed, and pending counts.
- The Playwright soak adds a separate local HTTP + JSON round trip to measure browser/network serialization overhead.
- Important limitation: these isolate Go report allocations and generic serialized IPC costs, but do **not** invoke Wails' private IPC transport. A definitive Wails transport measurement still requires an instrumented running Wails application. The test output must not be described as proof that Wails itself leaks or does not leak.

### 3. Chromium/WebView2 native allocations and allocator retention

- The WebView2 harness captures Chromium memory-infra allocator dumps before polling, during polling, and after polling is stopped and JS GC is forced.
- It records renderer process Private Bytes / Working Set, PartitionAlloc allocated bytes / committed bytes, Blink object counts, and active media-player allocations.
- The existing six-minute WebView2 playback soak and 50+50 track-transition checks remain in place.
- Interpretation:
  - If allocated bytes and live Blink/media objects rise with Private Bytes, that points to still-live native allocations.
  - If allocated bytes return near baseline but committed bytes / Private Bytes remain high, allocator retention is more likely than live-object leakage.
  - If media-player/Blink object counts increase across a fixed graph, investigate native media object lifetime separately.

### Execution status

- Diagnostic code is committed to `diagnostics/renderer-polling-memory-v2`; it is not merged into `dev`.
- A pull request is required to run the Windows WebView2 149 harness because the workflow gates that job to pull requests or manual dispatch.
- Results are pending CI execution. No root cause is claimed until the Go allocation test, browser soak, and WebView2 native memory samples have completed and been compared.
## 2026-12-04 — First layered test results (Windows CI)

### JS timer and transient object test — passed

Real source playback in Chromium was run for 90 seconds per mode: `native`, `web-audio`, `web-audio-with-timer`, and `web-audio-with-bridge`.
- Timer-only mode: 911 calls, 911 completed, 0 failed, 0 pending.
- HTTP/JSON proxy mode: 908 calls, 908 completed, 0 failed, 0 pending.
- Post-GC JS heap stayed around 0.66–0.70 MB during the tests; after stop it was 0.68 MB for timer-only and 0.69 MB for the bridge proxy.
- The extra JS heap after the timer/bridge modes was only about 0.04 MB and did not continue growing after GC.
- PartitionAlloc after playback differed by about 0.08 MB between Web Audio and timer-only, and about 0.31 MB between timer-only and HTTP/JSON proxy. This is far below the earlier 134.37 MB main Renderer growth and is not evidence of a retained JS object leak.

### WebView2 149 100 ms proxy test — passed

Runtime: `149.0.4022.62`; the test used the main Renderer frame and kept the same Web Audio graph active.
- 90-second polling window: 917 messages sent/received/acknowledged, 0 failed, 0 pending.
- JS heap used: 607,192 bytes before polling and 649,620 bytes after stop/GC (about +42 KB).
- PartitionAlloc allocated bytes: 884,428 before polling and 884,860 after stop (about +432 bytes); committed bytes increased by about 12 KB.
- Renderer Private Bytes moved from 43.09 MB before the proxy test to 45.13 MB after it, but samples fluctuated rather than increasing monotonically.
- This proxy uses WebView2 `postMessage`, not Wails' private IPC. It rules out a generic WebView2 message backlog in this harness, but does not yet rule out a Wails-specific transport issue.

### Native media and track lifecycle — passed

- Six-minute playback with **no polling**: Renderer Private Bytes increased from 43,085,824 to 47,230,976 bytes (+4,145,152 bytes). Media data-source allocation increased from 6,291,456 to 8,355,840 bytes (+2,064,384 bytes), with fluctuations during the interval.
- 50 shared-graph track transitions: Private Bytes changed by only +233,472 bytes; PartitionAlloc allocated bytes changed by +152,048 bytes and committed bytes by +143,360 bytes.
- 50 further transitions without suspending the graph: Private Bytes changed by +45,056 bytes; PartitionAlloc allocated bytes by +5,488 bytes and committed bytes by +8,192 bytes.
- Every transition reported zero retained old media sources, contexts, and worklets; the harness observed exactly one active WebMediaPlayer and one of each expected Blink audio object.
- 100 WebMediaPlayer instances were destroyed over the two transition loops. After stopping, Renderer Private Bytes fell to 35,614,720 bytes at 30 seconds and 34,193,408 bytes at 60 seconds.
- Interpretation: this does not show a per-track native media-object leak. It does show modest native media-buffer growth during continuous playback, but the memory falls after stop and the growth is much smaller than the earlier user reproduction.

### Wails-specific dispatcher test

- The Go service method itself passed the zero-allocation assertion (`0 allocs/op`). JSON encode/decode adds transient allocations.
- An additional test now exercises Wails v3.1's actual `BoundMethod.Call` decoder/reflection path and mirrors `MessageProcessor.processCallMethod` argument/result JSON marshaling and request-map insertion/deletion. Its CI result is pending.
- The WebView2 proxy is not a substitute for Wails transport. No conclusion about a Wails-specific Renderer leak will be made until this dispatcher test and any remaining transport-level evidence are reviewed.

### Current conclusion

- Hypothesis 1 (JS per-tick objects/closures retained): **not reproduced** in the 90-second timer-only test; post-GC heap is stable.
- Hypothesis 2 (generic request/response backlog): **not reproduced** in the WebView2 proxy; all 917 requests were acknowledged. Wails-specific dispatch/transport remains under test.
- Hypothesis 3 (native media allocations): modest native data-source growth exists during playback, but the 50+50 track tests show no cumulative per-track object leak and memory falls after stop. This does not yet explain the earlier 134.37 MB growth.
- The original production cause is therefore **not yet identified**. Next, inspect the Wails dispatcher allocation result; if that is also non-retaining, instrument the actual Wails transport in the running app rather than inferring from the proxy.