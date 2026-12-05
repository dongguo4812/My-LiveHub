//go:build !musicmemorydiag

package desktop

func htmlAudioDiagNativeNoopMessage() {}
func htmlAudioDiagNoopBindingEnter() {}
func htmlAudioDiagNoopBindingExit() {}
func htmlAudioDiagBindingOnlyEnter(string) {}
func htmlAudioDiagBindingOnlyExit(string, error) {}
func htmlAudioDiagBindingEnter(string) {}
func htmlAudioDiagBindingExit(string, error) {}
func htmlAudioDiagEngineEnter(string) {}
func htmlAudioDiagEngineExit(string, error) {}

func startHTMLAudioMemoryDiagnostic(*MusicService, string) error { return nil }

func htmlAudioMemoryDiagnosticSnapshot() HTMLAudioMemoryDiagnosticSnapshot {
	return HTMLAudioMemoryDiagnosticSnapshot{}
}
