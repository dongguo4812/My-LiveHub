# Unified logging platform

My-LiveHub uses one application logging pipeline for Go modules, Wails runtime
messages, frontend console output, and the standalone LOL Hex bar.

## Pipeline

1. The application opens the existing daily log file through `logging.New`.
2. `logging.NewHandler` creates the shared JSON slog handler and the explicit
   polling rate limiter.
3. Every module receives a module-scoped `logging.Logger`.
4. Legacy `log.Logger` producers use `logging.NewWriter`, which converts each
   line into the same structured JSON format.
5. Frontend console records cross the Wails binding as a JSON envelope and are
   written through the monitor service's shared logger.
6. The updater helper process writes to the same daily log directory with the
   `updater` module identifier.

## Logger API

Use the shared interface instead of creating module-local files or handlers:

```go
logger := logging.NewModuleLogger(sharedHandler, "music")
logger.Info("playback started", "track_id", trackID)
logger.Warn("provider response was delayed", "provider", provider)
logger.Error("playback failed", "error", err)

// Attach stable context to related records.
trackLogger := logger.With("track_id", trackID)
trackLogger.Info("metadata loaded")

// Only for recurring polling diagnostics.
pollLogger := logger.Polling()
pollLogger.Debug("playback snapshot refreshed", "state", state)
```

For Wails-bound service types, inject loggers through package-level
`Configure…Logger` functions or constructors. Do not expose a
`SetLogger(logging.Logger)` method on a registered Wails service: the interface
is not a serializable frontend binding parameter.

## Module identifiers

Use stable lowercase module identifiers:

| Module | Identifier |
|---|---|
| Main application and module lifecycle | `core` |
| Appearance and log settings | `appearance` |
| Music and lyrics | `music` |
| Video queue | `video` |
| Bilibili authentication, settings and adapter | `bilibili` |
| Danmaku | `danmaku` |
| Voice announcements | `voice` |
| Interaction rules | `interaction` |
| Scene browser source | `scene` |
| Live2D | `live2d` |
| Platform connections | `platform` |
| LOL Hex | `lolhex` |
| TFT | `tft` |
| OCR worker | `ocr` |
| LCU shared service | `lcu` |
| Screenshot selector | `screenshot` |
| Monitor and frontend heartbeat | `monitor` |
| Update service and helper | `updater` |
| Frontend without a more specific module | `frontend` |

## Rate-limiting policy

- Ordinary operations, user actions, state transitions, startup/shutdown events,
  and one-time results are not rate-limited.
- A recurring polling diagnostic must use `logger.Polling()` or
  `window.myLiveHubLog.polling(module, level, ...values)`.
- Only explicitly marked polling DEBUG/INFO records are eligible for duplicate
  suppression. The limiter key includes level, call site, module, and message.
- WARN and ERROR records are always written, including records marked
  `polling=true`; repeated failures must not disappear.
- Do not mark an event callback, a user action, or a state transition as
  polling just because it was triggered by a timer or subscription.

## Frontend logging

`main.ts` wraps `console.log/info/debug/warn/error/trace` and forwards records
with a JSON envelope containing `module`, `message`, and `polling`. The
module is inferred from the current window route unless a module is supplied
explicitly.

Use the explicit helper for a polling diagnostic:

```ts
window.myLiveHubLog?.polling('music', 'DEBUG', 'playback state refreshed', state)
```

Use `window.myLiveHubLog.event(module, level, ...values)` for a normal
module-scoped event. Do not use the polling helper for user operations.

The standalone LOL Hex bar posts polling diagnostics to its local
`/api/log` endpoint; the Go runtime routes them through the same module logger.

## Log format

All records use JSON Lines with common fields such as:

- `time`: timestamp with timezone
- `level`: DEBUG, INFO, WARN, or ERROR
- `msg`: message
- `module`: stable module identifier
- `source`: source location when available
- `polling`: present only on explicitly marked polling records
- additional structured attributes for operation-specific context

Development and production both retain DEBUG logging. The existing daily file
rotation and retention setting remain the storage policy.
