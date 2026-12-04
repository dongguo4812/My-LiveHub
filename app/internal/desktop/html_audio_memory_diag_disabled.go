//go:build !musicmemorydiag

package desktop

func htmlAudioDiagBindingEnter() {}
func htmlAudioDiagBindingExit(error) {}
func htmlAudioDiagEngineEnter() {}
func htmlAudioDiagEngineExit(error) {}

func (s *MusicService) StartHTMLAudioMemoryDiagnostic(string) error { return nil }
