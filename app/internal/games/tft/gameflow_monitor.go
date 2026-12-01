package tft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

const (
	tftStatsPollInterval    = 10 * time.Second
	tftHistoryRetryInterval = 10 * time.Second
)

var tftHistoryModes = []string{
	config.TFTRankedModeSolo,
	config.TFTRankedModeDoubleUp,
	config.TFTModeNormal,
}

type tftEoGStats struct {
	GameID    json.Number `json:"gameId"`
	QueueType string      `json:"queueType"`
	Stats     struct {
		GameLengthSeconds float64 `json:"gameLengthSeconds"`
		SetCoreName       string  `json:"setCoreName"`
		Players           []struct {
			PUUID       string `json:"PUUID"`
			FFaStanding int    `json:"ffaStanding"`
		} `json:"players"`
	} `json:"statsBlock"`
}

func tftEoGStatsPath() string {
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if localAppData == "" {
		return ""
	}
	return filepath.Join(localAppData, "TFT", "Saved", "Logs", "TFTEoGStats.json")
}

// readStableTFTEoGStats ignores the short interval in which the game client is
// rewriting its local stats file. A stable snapshot must also contain this
// account's PUUID and a usable game identifier.
func readStableTFTEoGStats(path, puuid string) (tftEoGStats, error) {
	if path == "" || strings.TrimSpace(puuid) == "" {
		return tftEoGStats{}, errors.New("TFT 结算文件路径或当前账号 PUUID 不可用")
	}
	first, err := os.ReadFile(path)
	if err != nil {
		return tftEoGStats{}, err
	}
	time.Sleep(250 * time.Millisecond)
	second, err := os.ReadFile(path)
	if err != nil {
		return tftEoGStats{}, err
	}
	if string(first) != string(second) {
		return tftEoGStats{}, errors.New("TFT 结算文件仍在写入")
	}
	var stats tftEoGStats
	decoder := json.NewDecoder(strings.NewReader(string(second)))
	decoder.UseNumber()
	if err := decoder.Decode(&stats); err != nil {
		return tftEoGStats{}, fmt.Errorf("解析 TFT 结算文件失败: %w", err)
	}
	if strings.TrimSpace(stats.GameID.String()) == "" || stats.GameID.String() == "0" {
		return tftEoGStats{}, errors.New("TFT 结算文件缺少 gameId")
	}
	if stats.Stats.GameLengthSeconds <= 0 {
		return tftEoGStats{}, errors.New("TFT 结算文件缺少有效对局时长")
	}
	foundAccount := false
	for _, player := range stats.Stats.Players {
		if player.PUUID == puuid {
			foundAccount = true
			break
		}
	}
	if !foundAccount {
		return tftEoGStats{}, errors.New("TFT 结算文件不包含当前账号 PUUID")
	}
	return stats, nil
}

func hasTFTMatchID(snapshots []TFTHistorySnapshot, gameID string) bool {
	for _, snapshot := range snapshots {
		for _, match := range snapshot.Matches {
			if match.MatchID == gameID {
				return true
			}
		}
	}
	return false
}

// captureKnownMatchIDs records the history already present before a newly
// observed local TFT gameId. This prevents a cached LCU response from being
// mistaken for the match currently being monitored.
func (s *TFTService) captureKnownMatchIDs() map[string]struct{} {
	known := make(map[string]struct{})
	if s == nil || s.historyService == nil || s.lcuService == nil {
		return known
	}
	puuid, err := s.currentPUUID()
	if err != nil {
		s.logf("[TFT] 自动同步：读取当前账号 PUUID 失败：%v", err)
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

func (s *TFTService) watchGameflow(ctx context.Context) {
	if s.lcuService == nil {
		return
	}
	ticker := time.NewTicker(tftStatsPollInterval)
	defer ticker.Stop()

	statsPath := tftEoGStatsPath()
	lastGameID := ""
	pendingGameID := ""
	knownMatchIDs := map[string]struct{}{}
	nextSyncAttempt := time.Time{}

	check := func() {
		if ctx.Err() != nil {
			return
		}
		s.refreshClientStates(ctx)
		if !s.lcuService.Snapshot().Available {
			return
		}
		puuid, err := s.currentPUUID()
		if err != nil {
			s.logf("[TFT] 自动同步：读取当前账号失败：%v", err)
			return
		}
		stats, err := readStableTFTEoGStats(statsPath, puuid)
		if err != nil {
			if !os.IsNotExist(err) && !strings.Contains(err.Error(), "仍在写入") {
				s.logf("[TFT] 自动同步：读取本地结算文件失败：%v", err)
			}
			return
		}
		gameID := stats.GameID.String()
		if lastGameID == "" {
			lastGameID = gameID
			knownMatchIDs = s.captureKnownMatchIDs()
			if _, exists := knownMatchIDs[gameID]; !exists {
				pendingGameID = gameID
				nextSyncAttempt = time.Now()
				s.logf("[TFT] 检测到当前结算文件对应的战绩尚未进入 LCU：gameId=%s；开始等待战绩入库", gameID)
			} else {
				s.logf("[TFT] 已记录当前 TFT 结算文件 gameId：%s", gameID)
			}
		} else if gameID != lastGameID {
			lastGameID = gameID
			pendingGameID = gameID
			knownMatchIDs = s.captureKnownMatchIDs()
			nextSyncAttempt = time.Now()
			s.mu.Lock()
			s.matchEnded = false
			s.mu.Unlock()
			s.logf("[TFT] 本地 TFT 结算文件 gameId 已变化：%s；等待 LCU 战绩入库", gameID)
		}

		if pendingGameID == "" || time.Now().Before(nextSyncAttempt) || ctx.Err() != nil {
			return
		}
		snapshots, refreshErr := s.refreshAllHistory(ctx, knownMatchIDs)
		if refreshErr != nil || !hasTFTMatchID(snapshots, pendingGameID) {
			nextSyncAttempt = time.Now().Add(tftHistoryRetryInterval)
			message := "本局战绩尚未出现在 LCU 历史中"
			if refreshErr != nil {
				message = refreshErr.Error()
			}
			s.mu.Lock()
			if s.runtimeCtx == ctx {
				s.health.Error = "自动同步 TFT 战绩失败，10 秒后重试：" + message
			}
			s.mu.Unlock()
			s.logf("[TFT] %s；gameId=%s", message, pendingGameID)
			return
		}

		s.mu.Lock()
		s.matchEnded = true
		s.mu.Unlock()
		if err := s.ClearRecognitionHistoryAndScreenshots(); err != nil {
			s.mu.Lock()
			if s.runtimeCtx == ctx {
				s.health.Error = "自动清理 TFT 对局截图失败，稍后重试：" + err.Error()
			}
			s.mu.Unlock()
			nextSyncAttempt = time.Now().Add(tftHistoryRetryInterval)
			return
		}
		pendingGameID = ""
		knownMatchIDs = nil
		s.mu.Lock()
		s.health.Error = ""
		s.mu.Unlock()
		s.logf("[TFT] 已确认本局 gameId=%s 的 LCU 战绩并保存三个模式历史；已清理本局截图与识别记录", gameID)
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

func (s *TFTService) refreshAllHistory(ctx context.Context, knownMatchIDs map[string]struct{}) ([]TFTHistorySnapshot, error) {
	snapshots := make([]TFTHistorySnapshot, 0, len(tftHistoryModes))
	var firstErr error
	for _, mode := range tftHistoryModes {
		if err := ctx.Err(); err != nil {
			return snapshots, err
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
	return snapshots, firstErr
}
