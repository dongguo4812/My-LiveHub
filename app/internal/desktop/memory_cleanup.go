package desktop

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

// StartAutomaticMemoryCleanup preserves the immediate-start behavior for callers
// that explicitly need it.
func StartAutomaticMemoryCleanup(logger logging.Logger, interval time.Duration) func() {
	return StartAutomaticMemoryCleanupAfter(logger, 0, interval)
}

// StartAutomaticMemoryCleanupAfter waits for startupDelay before the first
// cleanup, then repeats the operation at the requested interval.
func StartAutomaticMemoryCleanupAfter(logger logging.Logger, startupDelay, interval time.Duration) func() {
	if startupDelay < 0 {
		startupDelay = 0
	}
	if interval <= 0 {
		interval = time.Hour
	}
	if logger == nil {
		logger = logging.NewModuleLogger(nil, "memory")
	}

	cleanup := func(reason string) {
		// FreeOSMemory runs a GC and returns unused Go heap pages to the OS.
		// It cannot reclaim objects that remain reachable.
		debug.FreeOSMemory()
		trimmed, err := trimApplicationWorkingSets()
		if err != nil {
			logger.Warn("automatic memory cleanup partially completed",
				"reason", reason,
				"webview_processes_trimmed", trimmed,
				"error", err,
			)
			return
		}
		logger.Info("automatic memory cleanup completed",
			"reason", reason,
			"webview_processes_trimmed", trimmed,
		)
	}

	var once sync.Once
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		logger.Info("automatic memory cleanup scheduled",
			"startup_delay", startupDelay.String(),
			"interval", interval.String(),
		)
		if startupDelay > 0 {
			timer := time.NewTimer(startupDelay)
			defer timer.Stop()
			select {
			case <-stop:
				return
			case <-timer.C:
			}
		}
		cleanup("startup")
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				cleanup("hourly")
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
		<-done
	}
}
