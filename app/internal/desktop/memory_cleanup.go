package desktop

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

// StartAutomaticMemoryCleanup periodically returns reclaimable Go heap pages
// and asks Windows to trim the working sets of this process and its WebView2
// subprocesses. It does not claim to fix retained objects or native leaks.
func StartAutomaticMemoryCleanup(logger logging.Logger, interval time.Duration) func() {
	if interval <= 0 {
		interval = time.Hour
	}
	if logger == nil {
		logger = logging.NewModuleLogger(nil, "memory")
	}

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
				// FreeOSMemory performs a GC and returns unused Go heap pages
				// to the OS. It cannot reclaim objects still referenced by code.
				debug.FreeOSMemory()
				trimmed, err := trimApplicationWorkingSets()
				if err != nil {
					logger.Warn("automatic memory cleanup partially completed", "webview_processes_trimmed", trimmed, "error", err)
					continue
				}
				logger.Info("automatic memory cleanup completed", "webview_processes_trimmed", trimmed)
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
		<-done
	}
}
