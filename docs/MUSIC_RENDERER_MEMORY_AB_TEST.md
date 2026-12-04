# Music Renderer Memory A/B Test — 2026-12-04

## Purpose

Temporarily disable only the two 100 ms playback-status polling paths on `dev`, then compare a 30-minute real music playback run against the previous measurements. This is a diagnostic change, not a production fix.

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
6. Compare against the previous 29-minute active-session sample:
   - Renderer PID 27564: Private Bytes +134.37 MB; Working Set +136.36 MB.
   - Renderer PID 20352: Private Bytes +26.77 MB; Working Set +27.12 MB.
   - These old PIDs are historical references only; compare growth rates and roles, not PID numbers.

## Interpretation

- If both Renderer growth slopes fall materially during a comparable 30-minute playback session, the two polling paths become strong causal candidates. They must then be re-enabled separately in controlled A/B runs to identify which one is responsible.
- If growth remains comparable, these two 100 ms polling paths are unlikely to be the primary cause; continue investigating media/Web Audio, Chromium native resources, and allocator retention.
- One successful half-hour run is evidence, not final proof. Repeatability and a reversible re-enable test are required before declaring causality.

## Scope / safety

- No Go backend, media pipeline, Web Audio graph, AudioWorklet, or playback event listener behavior was intentionally changed.
- No production release branch was changed.
- Restore both 100 ms polling paths after the diagnostic unless subsequent controlled testing establishes a permanent replacement.
