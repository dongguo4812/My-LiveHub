package tft

import (
 "context"
 "time"
)

func (s *TFTService) refreshClientStates(ctx context.Context) {
 if s==nil || ctx==nil || ctx.Err()!=nil { return }
 var lcuAvailable bool
 var lcuMessage string
 if s.lcuService!=nil { snap:=s.lcuService.Snapshot(); lcuAvailable=snap.Available; lcuMessage=snap.Message } else { lcuMessage="共享 LCU 服务不可用" }
 detectCtx,cancel:=context.WithTimeout(ctx,4*time.Second)
 raw,err:=queryTFTProcessState(detectCtx)
 cancel()
 s.mu.Lock()
 s.health.LCUAvailable=lcuAvailable
 s.health.LCUMessage=lcuMessage
 if err!=nil {
  s.health.TFTDetectionError=err.Error()
  s.mu.Unlock()
  s.emitEvent("tft:health", s.GetHealth())
  return
 }
 running,windowFound,title,parseErr:=parseTFTProcessState(raw)
 if parseErr!=nil {
  s.health.TFTDetectionError="解析 TFT 进程信息失败："+parseErr.Error()
  s.mu.Unlock()
  s.emitEvent("tft:health", s.GetHealth())
  return
 }
 s.health.TFTProcessRunning=running
 s.health.TFTWindowFound=windowFound
 s.health.TFTWindowTitle=title
 s.health.TFTDetectionError=""
 s.mu.Unlock()
 s.emitEvent("tft:health", s.GetHealth())
}
