//go:build !musicmemorydiag

package desktop

func htmlAudioDiagNoopBindingEnter() {}
func htmlAudioDiagNoopBindingExit() {}
func htmlAudioDiagNoopBindingEnter() {}
func htmlAudioDiagNoopBindingExit() {}
func htmlAudioDiagBindingEnter(string) {}
func htmlAudioDiagBindingExit(string, error) {}
func htmlAudioDiagEngineEnter(string) {}
func htmlAudioDiagEngineExit(string, error) {}

func startHTMLAudioMemoryDiagnostic(*MusicService, string) error { return nil }

func htmlAudioMemoryDiagnosticSnapshot() HTMLAudioMemoryDiagnosticSnapshot {
	return HTMLAudioMemoryDiagnosticSnapshot{}
}
