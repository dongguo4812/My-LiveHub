//go:build !musicmemorydiag

package desktop

func htmlAudioDiagBindingEnter() {}
func htmlAudioDiagBindingExit(error) {}
func htmlAudioDiagEngineEnter() {}
func htmlAudioDiagEngineExit(error) {}

func startHTMLAudioMemoryDiagnostic(*MusicService, string) error { return nil }
