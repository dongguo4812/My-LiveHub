package tft

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

const (
	tftGameflowPollInterval = 10 * time.Second
	tftHistoryRetryInterval = 10 * time.Second
	tftHistorySettleDelay   = 10 * time.Second
)

var tftHistoryModes = []string{
	config.TFTRankedModeSolo,
	config.TFTRankedModeDoubleUp,
	config.TFTModeNormal,
}

func isTFTGameflowSourcePhase(phase string) bool {
	switch phase {
	case "InProgress", "Reconnect", "WaitingForStats":
		return true
	default:
		return false
	}
}

func isTFTGameflowEndPhase(phase string) bool {
	return phase == "PreEndOfGame" || phase == "EndOfGame"
}

func isTFTGameflowEndTransition(previous, current string) bool {
	return isTFTGameflowSourcePhase(previous) && isTFTGameflowEndPhase(current)
}

func (s *TFTService) readGameflowPhase(ctx context.Context) (string, error) {
	if s == nil || s.lcuService == nil {
		return "", errors.New("共享 LCU 服务不可用")
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := s.lcuService.Get(requestCtx, "/lol-gameflow/v1/gameflow-phase")
	if err != nil {
		return "", err
	}
	value, err := decodeTFTJSON(result.Body)
	if err != nil {
		return "", fmt.Errorf("解析游戏阶段失败: %w", err)
	}
	phase, ok := value.(string)
	if !ok || phase == "" {
		return "", errors.New("游戏阶段响应不是有效字符串")
	}
	return phase, nil
}

// captureKnownMatchIDs records the history already present when a match starts.
// The post-game retry loop uses this baseline to avoid treating an older record
// returned by the cached LCU endpoint as the newly completed match.
func (s *TFTService) captureKnownMatchIDs() map[string]struct{} {
	known := make(map[string]struct{})
	if s == nil || s.historyService == nil || s.lcuService == nil {
		return known
	}
	puuid, err := s.currentPUUID()
	if err != nil {
		s.logf("[TFT] 自动同步：对局开始时读取 PUUID 失败：%v", err)
		return known
	}
	for _, mode := range tftHistoryModes {
		snapshot, err := s.historyService.Snapshot(puuid, mode)
		if err != nil {
			s.logf("[TFT] 自动同步：读取 %s 历史基线失败：%v", mode, err)
			continue
		}
		for _, match := range snapshot.Matches {
			if match.MatchID != "" {
				known[match.MatchID] = struct{}{}
			}
		}
	}
	return known
}

func hasNewTFTMatch(snapshots []TFTHistorySnapshot, known map[string]struct{}) bool {
	for _, snapshot := range snapshots {
		for _, match := range snapshot.Matches {
			if match.MatchID == "" {
				continue
			}
			if _, exists := known[match.MatchID]; !exists {
				return true
			}
		}
	}
	return false
}

// watchGameflow polls the local LCU every 10 seconds. A source-phase to
// PreEndOfGame/EndOfGame transition starts a 10-second settle delay, after
// which history is refreshed every 10 seconds until a new gameId is persisted.
func (s *TFTService) watchGameflow(ctx context.Context) {
	if s.lcuService == nil {
		return
	}
	ticker := time.NewTicker(tftGameflowPollInterval)
	defer ticker.Stop()

	previousPhase := ""
	trackingMatch := false
	knownMatchIDs := map[string]struct{}{}
	pendingCleanup := false
	pendingSync := false
	nextSyncAttempt := time.Time{}

	check := func() {
		if ctx.Err() != nil {
			return
		}
		s.refreshClientStates(ctx)
		if s.lcuService.Snapshot().Available {
			phase, err := s.readGameflowPhase(ctx)
			if err == nil {
				if isTFTGameflowSourcePhase(phase) && !trackingMatch && !pendingSync {
					knownMatchIDs = s.captureKnownMatchIDs()
					trackingMatch = true
					s.mu.Lock()
					s.matchEnded = false
					s.mu.Unlock()
					s.logf("[TFT] 已记录本局开始前的战绩 gameId：%d 条", len(knownMatchIDs))
				}
				if !pendingSync && isTFTGameflowEndTransition(previousPhase, phase) {
					s.mu.Lock()
					s.matchEnded = true
					s.mu.Unlock()
					pendingCleanup = true
					pendingSync = true
					nextSyncAttempt = time.Now().Add(tftHistorySettleDelay)
					s.logf("[TFT] 检测到对局阶段变化：%s -> %s；10 秒后开始同步战绩", previousPhase, phase)
				}
				previousPhase = phase
			}
		}

		if pendingCleanup && ctx.Err() == nil {
			if err := s.ClearRecognitionHistoryAndScreenshots(); err != nil {
				s.mu.Lock()
				if s.runtimeCtx == ctx {
					s.health.Error = "自动清理 TFT 对局截图失败，稍后重试：" + err.Error()
				}
				s.mu.Unlock()
				return
			}
			pendingCleanup = false
			s.logf("[TFT] 已确认对局结束，自动清理本局截图与识别记录")
		}

		if !pendingSync || time.Now().Before(nextSyncAttempt) || ctx.Err() != nil {
			return
		}
		found, err := s.refreshAllHistory(ctx, knownMatchIDs)
		if err != nil || !found {
			nextSyncAttempt = time.Now().Add(tftHistoryRetryInterval)
			message := "最新 TFT 对局尚未出现在 LCU 历史中"
			if err != nil {
				message = err.Error()
			}
			s.mu.Lock()
			if s.runtimeCtx == ctx {
				s.health.Error = "自动同步 TFT 战绩失败，10 秒后重试：" + message
			}
			s.mu.Unlock()
			s.logf("[TFT] %s", message)
			return
		}
		pendingSync = false
		trackingMatch = false
		knownMatchIDs = nil
		s.mu.Lock()
		s.health.Error = ""
		s.mu.Unlock()
		s.logf("[TFT] 已从本地 LCU 获取并保存本局 TFT 战绩")
	}

	check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func (s *TFTService) refreshAllHistory(ctx context.Context, knownMatchIDs map[string]struct{}) (bool, error) {
	snapshots := make([]TFTHistorySnapshot, 0, len(tftHistoryModes))
	var firstErr error
	for _, mode := range tftHistoryModes {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if s.lcuService == nil || !s.lcuService.Snapshot().Available {
			if firstErr == nil {
				firstErr = errors.New("游戏客户端暂时不可用")
			}
			continue
		}
		snapshot, err := s.RefreshHistory(mode)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("同步 %s 战绩失败: %w", mode, err)
			}
			continue
		}
		snapshots = append(snapshots, snapshot)
	}
	return hasNewTFTMatch(snapshots, knownMatchIDs), firstErr
}
