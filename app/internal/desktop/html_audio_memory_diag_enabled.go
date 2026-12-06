//go:build musicmemorydiag

package desktop

import (
	"context"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

var htmlAudioDiagLogger = logging.NewModuleLogger(nil, "music").Polling()

var htmlAudioMemoryDiag struct {
	bindingEntered atomic.Uint64
	bindingReturned atomic.Uint64
	bindingErrors atomic.Uint64
	bindingInFlight atomic.Int64
	bindingPeak atomic.Int64
	timeupdateBindingEntered atomic.Uint64
	timeupdateBindingReturned atomic.Uint64
	engineEntered atomic.Uint64
	engineReturned atomic.Uint64
	engineErrors atomic.Uint64
	engineInFlight atomic.Int64
	enginePeak atomic.Int64
	timeupdateEngineEntered atomic.Uint64
	timeupdateEngineReturned atomic.Uint64
	nativeNoopMessages atomic.Uint64
	noopBindingEntered atomic.Uint64
	noopBindingReturned atomic.Uint64
	bindingOnlyEntered atomic.Uint64
	bindingOnlyReturned atomic.Uint64
	lastHeapSample atomic.Int64
}

func updateHTMLAudioDiagPeak(target *atomic.Int64, value int64) {
	for current := target.Load(); value > current; current = target.Load() {
		if target.CompareAndSwap(current, value) { return }
	}
}

func htmlAudioDiagNativeNoopMessage() { htmlAudioMemoryDiag.nativeNoopMessages.Add(1) }

func htmlAudioDiagNoopBindingEnter() { htmlAudioMemoryDiag.noopBindingEntered.Add(1) }
func htmlAudioDiagNoopBindingExit() { htmlAudioMemoryDiag.noopBindingReturned.Add(1) }
func htmlAudioDiagBindingOnlyEnter(event string) {
	if event == "timeupdate" { htmlAudioMemoryDiag.bindingOnlyEntered.Add(1) }
}
func htmlAudioDiagBindingOnlyExit(event string, _ error) {
	if event == "timeupdate" { htmlAudioMemoryDiag.bindingOnlyReturned.Add(1) }
}

func htmlAudioDiagBindingEnter(event string) {
	htmlAudioMemoryDiag.bindingEntered.Add(1)
	if event == "timeupdate" { htmlAudioMemoryDiag.timeupdateBindingEntered.Add(1) }
	updateHTMLAudioDiagPeak(&htmlAudioMemoryDiag.bindingPeak, htmlAudioMemoryDiag.bindingInFlight.Add(1))
}

func htmlAudioDiagBindingExit(event string, err error) {
	htmlAudioMemoryDiag.bindingReturned.Add(1)
	if event == "timeupdate" { htmlAudioMemoryDiag.timeupdateBindingReturned.Add(1) }
	if err != nil { htmlAudioMemoryDiag.bindingErrors.Add(1) }
	htmlAudioMemoryDiag.bindingInFlight.Add(-1)
	htmlAudioDiagMaybeLog()
}

func htmlAudioDiagEngineEnter(event string) {
	htmlAudioMemoryDiag.engineEntered.Add(1)
	if event == "timeupdate" { htmlAudioMemoryDiag.timeupdateEngineEntered.Add(1) }
	updateHTMLAudioDiagPeak(&htmlAudioMemoryDiag.enginePeak, htmlAudioMemoryDiag.engineInFlight.Add(1))
}

func htmlAudioDiagEngineExit(event string, err error) {
	htmlAudioMemoryDiag.engineReturned.Add(1)
	if event == "timeupdate" { htmlAudioMemoryDiag.timeupdateEngineReturned.Add(1) }
	if err != nil { htmlAudioMemoryDiag.engineErrors.Add(1) }
	htmlAudioMemoryDiag.engineInFlight.Add(-1)
}

func htmlAudioDiagMaybeLog() {
	now := time.Now().Unix()
	last := htmlAudioMemoryDiag.lastHeapSample.Load()
	if now-last < 60 || !htmlAudioMemoryDiag.lastHeapSample.CompareAndSwap(last, now) { return }
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	htmlAudioDiagLogger.Info("HTMLAudio memory diagnostics",
		"binding_entered", htmlAudioMemoryDiag.bindingEntered.Load(),
		"binding_returned", htmlAudioMemoryDiag.bindingReturned.Load(),
		"binding_errors", htmlAudioMemoryDiag.bindingErrors.Load(),
		"binding_inflight", htmlAudioMemoryDiag.bindingInFlight.Load(),
		"binding_peak", htmlAudioMemoryDiag.bindingPeak.Load(),
		"engine_entered", htmlAudioMemoryDiag.engineEntered.Load(),
		"engine_returned", htmlAudioMemoryDiag.engineReturned.Load(),
		"engine_errors", htmlAudioMemoryDiag.engineErrors.Load(),
		"engine_inflight", htmlAudioMemoryDiag.engineInFlight.Load(),
		"engine_peak", htmlAudioMemoryDiag.enginePeak.Load(),
		"heap_alloc", mem.HeapAlloc,
		"heap_objects", mem.HeapObjects,
		"heap_sys", mem.HeapSys,
		"num_gc", mem.NumGC)
}

func startHTMLAudioMemoryDiagnostic(s *MusicService, mediaURL string) error {
	if s == nil { return nil }
	if !s.GetStatus().Running {
		if err := s.start(context.Background()); err != nil { return err }
	}
	s.mu.RLock()
	engine := s.engine
	s.mu.RUnlock()
	resourceEngine, ok := engine.(interface {
		LoadResource(context.Context, music.Track, music.PlaybackResource) error
	})
	if !ok { return nil }
	const sourceID = "mylivehub-memory-diagnostic"
	track := music.Track{
		ID: "wails-memory-diagnostic",
		SourceID: sourceID,
		LXSourceKey: sourceID,
		Title: "My-LiveHub memory diagnostic",
		Artist: "diagnostic",
		DurationMS: 3600000,
	}
	resource := music.PlaybackResource{URL: mediaURL, SourceID: sourceID, TrackID: track.ID}
	return resourceEngine.LoadResource(context.Background(), track, resource)
}

func htmlAudioMemoryDiagnosticSnapshot() HTMLAudioMemoryDiagnosticSnapshot {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return HTMLAudioMemoryDiagnosticSnapshot{
		BindingEntered: htmlAudioMemoryDiag.bindingEntered.Load(),
		BindingReturned: htmlAudioMemoryDiag.bindingReturned.Load(),
		BindingErrors: htmlAudioMemoryDiag.bindingErrors.Load(),
		BindingInFlight: htmlAudioMemoryDiag.bindingInFlight.Load(),
		BindingPeak: htmlAudioMemoryDiag.bindingPeak.Load(),
		TimeupdateBindingEntered: htmlAudioMemoryDiag.timeupdateBindingEntered.Load(),
		TimeupdateBindingReturned: htmlAudioMemoryDiag.timeupdateBindingReturned.Load(),
		TimeupdateEngineEntered: htmlAudioMemoryDiag.timeupdateEngineEntered.Load(),
		TimeupdateEngineReturned: htmlAudioMemoryDiag.timeupdateEngineReturned.Load(),
		NativeNoopMessages: htmlAudioMemoryDiag.nativeNoopMessages.Load(),
		EngineEntered: htmlAudioMemoryDiag.engineEntered.Load(),
		EngineReturned: htmlAudioMemoryDiag.engineReturned.Load(),
		EngineErrors: htmlAudioMemoryDiag.engineErrors.Load(),
		EngineInFlight: htmlAudioMemoryDiag.engineInFlight.Load(),
		EnginePeak: htmlAudioMemoryDiag.enginePeak.Load(),
		HeapAlloc: mem.HeapAlloc,
		HeapObjects: mem.HeapObjects,
		HeapSys: mem.HeapSys,
		NumGC: mem.NumGC,
		NoopBindingEntered: htmlAudioMemoryDiag.noopBindingEntered.Load(),
		NoopBindingReturned: htmlAudioMemoryDiag.noopBindingReturned.Load(),
		BindingOnlyEntered: htmlAudioMemoryDiag.bindingOnlyEntered.Load(),
		BindingOnlyReturned: htmlAudioMemoryDiag.bindingOnlyReturned.Load(),
	}
}
