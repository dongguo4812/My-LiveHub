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
	tftHistoryRetryInterval = 30 * time.Second
)

var tftHistoryModes = []string{
	config.TFTRankedModeSolo,
	config.TFTRankedModeDoubleUp,
	config.TFTModeNormal,
}

func isTFTGameflowActive(phase string) bool {
	switch phase {
	case "GameStart", "InProgress", "WaitingForStats", "PreEndOfGame", "EndOfGame", "Reconnect":
		return true
	default:
		return false
	}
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

// watchGameflow monitors TFT-owned LCU gameflow. A confirmed active-to-idle
// transition cleans this match's screenshots/history, then syncs match history.
func (s *TFTService) watchGameflow(ctx context.Context) {
	if s.lcuService == nil {
		return
	}
	ticker := time.NewTicker(tftGameflowPollInterval)
	defer ticker.Stop()

	wasInGame := false
	pendingCleanup := false
	pendingSync := false
	nextRetry := time.Time{}

	check := func() {
		if ctx.Err() != nil {
			return
		}
		s.refreshClientStates(ctx)
		if s.lcuService.Snapshot().Available {
			phase, err := s.readGameflowPhase(ctx)
			if err == nil {
				inGame := isTFTGameflowActive(phase)
				if inGame {
					wasInGame = true
					if !pendingCleanup {
						s.mu.Lock()
						s.matchEnded = false
						s.mu.Unlock()
					}
				} else if wasInGame {
					wasInGame = false
					s.mu.Lock()
					s.matchEnded = true
					s.mu.Unlock()
					pendingCleanup = true
					pendingSync = true
					nextRetry = time.Time{}
				}
			}
		}

		if pendingCleanup && ctx.Err() == nil {
			if err := s.ClearRecognitionHistoryAndScreenshots(); err != nil {
				s.mu.Lock()
				if s.runtimeCtx == ctx { s.health.Error = "自动清理 TFT 对局截图失败，稍后重试：" + err.Error() }
				s.mu.Unlock()
				return
			}
			pendingCleanup = false
			if wasInGame {
				s.mu.Lock()
				s.matchEnded = false
				s.mu.Unlock()
			}
			s.logf("[TFT] 已确认对局结束，自动清理本局截图与识别记录")
		}
		if !pendingSync || time.Now().Before(nextRetry) || ctx.Err() != nil {
			return
		}
		if err := s.refreshAllHistory(ctx); err != nil {
			nextRetry = time.Now().Add(tftHistoryRetryInterval)
			s.mu.Lock()
			if s.runtimeCtx == ctx {
				s.health.Error = "自动同步 TFT 战绩失败，稍后重试：" + err.Error()
			}
			s.mu.Unlock()
			return
		}
		pendingSync = false
		s.mu.Lock()
		s.health.Error = ""
		s.mu.Unlock()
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

func (s *TFTService) refreshAllHistory(ctx context.Context) error {
	for _, mode := range tftHistoryModes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.lcuService == nil || !s.lcuService.Snapshot().Available {
			return errors.New("游戏客户端暂时不可用")
		}
		snapshot, err := s.RefreshHistory(mode)
		if err != nil {
			return fmt.Errorf("同步 %s 战绩失败: %w", mode, err)
		}
		if snapshot.UpdatedAt.IsZero() {
			return fmt.Errorf("同步 %s 战绩未获得有效历史数据", mode)
		}
	}
	return nil
}
