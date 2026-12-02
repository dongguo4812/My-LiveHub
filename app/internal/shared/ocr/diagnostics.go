package ocr

func (s *Service) ProcessID() int {
	if s==nil{return 0};s.mu.Lock();defer s.mu.Unlock()
	if s.command==nil||s.command.Process==nil||s.done==nil{return 0}
	select{case<-s.done:return 0;default:return s.command.Process.Pid}
}
