package desktop

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

// StartAutomaticMemoryCleanup immediately performs one cleanup, then repeats
// it at the requested interval. It returns a function that stops the scheduler.
func StartAutomaticMemoryCleanup(logger logging.Logger, interval time.Duration) func() {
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

	// Match the user's observed behavior: perform the acceleration once as
	// soon as the application starts, rather than waiting for the first tick.
	cleanup("startup")

	var once sync.Once
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		logger.Info("automatic memory cleanup scheduled", "interval", interval.String())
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
