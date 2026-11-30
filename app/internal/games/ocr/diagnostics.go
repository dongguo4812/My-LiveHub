package ocr

// ProcessID returns the live worker PID, or zero when the worker is stopped
// or has already exited.
func (s *Service) ProcessID() int {
	if s == nil { return 0 }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.command == nil || s.command.Process == nil || s.done == nil { return 0 }
	select {
	case <-s.done:
		return 0
	default:
		return s.command.Process.Pid
	}
}
