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
