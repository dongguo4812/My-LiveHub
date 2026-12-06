package tft

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	tftLogPollInterval      = 250 * time.Millisecond
	tftHistoryRetryInterval = 10 * time.Second
)

var tftHistoryModes = []string{"solo", "double_up", "normal"}

func tftLogPath() string {
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if localAppData == "" { return "" }
	return filepath.Join(localAppData, "TFT", "Saved", "Logs", "TFT.log")
}

type tftLogEvent struct {
	endOfGameSummary bool
	enteredInGame bool
}

func parseTFTLogEvent(line string) tftLogEvent {
	return tftLogEvent{
		endOfGameSummary: strings.Contains(line, "Entering LobbyState[ETFTLobbyState::EndOfGameSummary]"),
		enteredInGame: strings.Contains(line, "Entering LobbyState[ETFTLobbyState::InGame]"),
	}
}

// tftLogMonitor keeps a delete-shareable handle so Windows can rotate TFT.log
// while the monitor can still reliably distinguish the old and new files.
type tftLogMonitor struct {
	path string
	file *os.File
	info os.FileInfo
	offset int64
	pendingLine string
	startupEvents []tftLogEvent
	startupEventsRead bool
}

func newTFTLogMonitor(path string) *tftLogMonitor {
	m := &tftLogMonitor{path:path}
	if strings.TrimSpace(path)=="" { return m }
	info, err := os.Stat(path)
	if err != nil { return m }
	file, err := openTFTLogReadFile(path)
	if err != nil { return m }
	openedInfo, err := file.Stat()
	if err != nil { _ = file.Close(); return m }
	m.file, m.info, m.offset = file, openedInfo, info.Size()
	// Recover the most recent relevant transition from the existing log. This
	// catches a game that ended before the TFT module started without replaying
	// an old EndOfGameSummary when a newer InGame transition is present.
	const startupScanLimit = int64(256 * 1024)
	start := info.Size() - startupScanLimit
	if start < 0 { start = 0 }
	if start < info.Size() {
		buf := make([]byte, info.Size()-start)
		if _, readErr := file.ReadAt(buf, start); readErr == nil || readErr == io.EOF {
			if start > 0 {
				if newline := strings.IndexByte(string(buf), '\n'); newline >= 0 { buf = buf[newline+1:] } else { buf = nil }
			}
			var latest tftLogEvent
			for _, line := range strings.Split(string(buf), "\n") {
				event := parseTFTLogEvent(strings.TrimSuffix(line, "\r"))
				if event.enteredInGame || event.endOfGameSummary { latest = event }
			}
			if latest.endOfGameSummary { m.startupEvents = append(m.startupEvents, latest) }
		}
	}
	return m
}

func (m *tftLogMonitor) closeFile() {
	if m.file != nil { _ = m.file.Close() }
	m.file = nil
	m.info = nil
	m.offset = 0
	m.pendingLine = ""
}

func (m *tftLogMonitor) reopen(currentInfo os.FileInfo, fromStart bool) error {
	if m.file != nil { _ = m.file.Close() }
	file, err := openTFTLogReadFile(m.path)
	if err != nil { m.file=nil; m.info=nil; return err }
	info, err := file.Stat()
	if err != nil { _ = file.Close(); return err }
	m.file, m.info = file, info
	if fromStart { m.offset=0; m.pendingLine="" }
	return nil
}

func (m *tftLogMonitor) readEvents() ([]tftLogEvent, error) {
	if m == nil || strings.TrimSpace(m.path)=="" { return nil, errors.New("TFT 日志路径不可用") }
	currentInfo, err := os.Stat(m.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) { m.closeFile(); return nil,nil }
		return nil,err
	}
	if m.file == nil {
		if err := m.reopen(currentInfo, m.info == nil || !os.SameFile(m.info,currentInfo)); err != nil { return nil,err }
	} else {
		openedInfo, statErr := m.file.Stat()
		if statErr != nil { return nil,statErr }
		if !os.SameFile(openedInfo,currentInfo) || currentInfo.Size()<m.offset {
			if err := m.reopen(currentInfo,true); err != nil { return nil,err }
		}
	}
	if !m.startupEventsRead {
		m.startupEventsRead = true
		if len(m.startupEvents) > 0 {
			events := append([]tftLogEvent(nil), m.startupEvents...)
			m.startupEvents = nil
			return events, nil
		}
	}
	if currentInfo.Size()<=m.offset { return nil,nil }
	if _,err := m.file.Seek(m.offset,io.SeekStart); err!=nil { return nil,err }
	data,err:=io.ReadAll(m.file)
	if err!=nil { return nil,err }
	m.offset+=int64(len(data))
	m.pendingLine+=string(data)
	lines:=strings.Split(m.pendingLine,"\n")
	m.pendingLine=lines[len(lines)-1]
	events:=make([]tftLogEvent,0,1)
	for _,line:=range lines[:len(lines)-1] {
		event:=parseTFTLogEvent(strings.TrimSuffix(line,"\r"))
		if event.endOfGameSummary || event.enteredInGame { events=append(events,event) }
	}
	return events,nil
}

func (s *TFTService) watchTFTStats(ctx context.Context) {
	events:=make(chan tftLogEvent,8)
	logWatcherDone:=make(chan struct{})
	go func(){ defer close(logWatcherDone); s.watchTFTLog(ctx,events) }()
	defer func(){ <-logWatcherDone }()
	retryTicker:=time.NewTicker(tftHistoryRetryInterval); defer retryTicker.Stop()
	syncPending,clearPending:=false,false
	for {
		select {
		case <-ctx.Done(): return
		case event:=<-events:
			if event.enteredInGame {
				s.mu.Lock(); s.matchEnded=false; s.mu.Unlock()
				s.logf("[TFT] TFT.log 状态进入 InGame")
			}
			if event.endOfGameSummary {
				s.mu.Lock(); s.matchEnded=true; s.mu.Unlock()
				syncPending=true; clearPending=true
				s.logf("[TFT] 检测到 EndOfGameSummary：开始自动更新战绩并清空 TFT 海克斯截图")
				if err:=s.ClearRecognitionHistoryAndScreenshots(); err!=nil {
					s.warnf("[TFT] 自动清空 TFT 海克斯截图失败，将重试", "error", err)
				} else { clearPending=false; s.logf("[TFT] 已自动清空 TFT 海克斯截图及识别记录") }
				if s.lcuService!=nil && s.lcuService.Snapshot().Available {
					refreshCtx,cancel:=context.WithTimeout(ctx,5*time.Minute)
					_,err:=s.refreshAllHistory(refreshCtx); cancel()
					if err==nil {
						syncPending=false
						s.mu.Lock(); if s.runtimeCtx==ctx { s.health.Error="" }; s.mu.Unlock()
						s.logf("[TFT] 已根据 EndOfGameSummary 自动刷新单人排位、双人排位和普通匹配战绩")
					} else {
						s.mu.Lock(); if s.runtimeCtx==ctx { s.health.Error="自动更新 TFT 战绩失败，10 秒后重试："+err.Error() }; s.mu.Unlock()
						s.warnf("[TFT] 自动更新三个模式战绩失败，将重试", "error", err)
					}
				}
			}
		case <-retryTicker.C:
			s.refreshClientStates(ctx)
			if !syncPending && !clearPending { continue }
			if clearPending {
				if err:=s.ClearRecognitionHistoryAndScreenshots(); err!=nil { s.pollingLogf("[TFT] 自动清空 TFT 海克斯截图重试失败：%v",err) } else { clearPending=false; s.logf("[TFT] TFT 海克斯截图及识别记录已清空") }
			}
			if !syncPending || s.lcuService==nil || !s.lcuService.Snapshot().Available { continue }
			refreshCtx,cancel:=context.WithTimeout(ctx,5*time.Minute)
			_,err:=s.refreshAllHistory(refreshCtx); cancel()
			if err!=nil {
				s.mu.Lock(); if s.runtimeCtx==ctx { s.health.Error="自动更新 TFT 战绩失败，10 秒后重试："+err.Error() }; s.mu.Unlock()
				s.pollingLogf("[TFT] 自动更新三个模式战绩失败，将重试：%v",err); continue
			}
			syncPending=false
			s.mu.Lock(); if s.runtimeCtx==ctx { s.health.Error="" }; s.mu.Unlock()
			s.logf("[TFT] 已根据 EndOfGameSummary 自动刷新单人排位、双人排位和普通匹配战绩")
		}
	}
}

func (s *TFTService) watchTFTLog(ctx context.Context, events chan<- tftLogEvent) {
	monitor:=newTFTLogMonitor(tftLogPath()); defer monitor.closeFile()
	ticker:=time.NewTicker(tftLogPollInterval); defer ticker.Stop()
	for {
		select {
		case <-ctx.Done(): return
		case <-ticker.C:
			newEvents,err:=monitor.readEvents()
			if err!=nil { if !errors.Is(err,os.ErrNotExist) { s.pollingLogf("[TFT] 读取 TFT.log 增量失败：%v",err) }; continue }
			for _,event:=range newEvents { select { case events<-event: case <-ctx.Done(): return } }
		}
	}
}

func (s *TFTService) refreshAllHistory(ctx context.Context) ([]TFTHistorySnapshot,error) {
	snapshots:=make([]TFTHistorySnapshot,0,len(tftHistoryModes))
	var firstErr error
	for _,mode:=range tftHistoryModes {
		if err:=ctx.Err(); err!=nil { return snapshots,err }
		if s.lcuService==nil || !s.lcuService.Snapshot().Available {
			if firstErr==nil { firstErr=errors.New("游戏客户端暂时不可用") }; continue
		}
		snapshot,err:=s.RefreshHistory(mode)
		if err!=nil { if firstErr==nil { firstErr=err }; continue }
		snapshots=append(snapshots,snapshot)
	}
	if len(snapshots) > 0 { s.emitEvent("tft:history", snapshots) }
	return snapshots,firstErr
}
