package tft

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type TFTBatchSummary struct {
	AveragePlacement float64       `json:"average_placement"`
	CurrentBatchCount int           `json:"current_batch_count"`
	TotalMatchCount int             `json:"total_match_count"`
	CurrentBatchStartedAt int64     `json:"current_batch_started_at"`
	ManualBoundaryMS int64          `json:"manual_boundary_ms"`
	RecentMatches []TFTMatchRecord  `json:"recent_matches"`
	MaxGames int                    `json:"max_games"`
	BatchGapMin int                 `json:"batch_gap_min"`
}

type tftManualBatchBoundary struct {
	ManualBoundaryMS int64 `json:"manual_boundary_ms"`
}

func (s *TFTHistoryService) batchBoundaryPath(puuid, mode string) string {
	hash := s.storagePath(puuid, mode)
	return filepath.Join(filepath.Dir(hash), mode+".batch.json")
}

func (s *TFTHistoryService) ManualBoundary(puuid, mode string) (int64, error) {
	if s == nil || strings.TrimSpace(puuid) == "" || !validTFTMode(mode) {
		return 0, errors.New("TFT 批次参数无效")
	}
	raw, err := os.ReadFile(s.batchBoundaryPath(puuid, mode))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var value tftManualBatchBoundary
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, err
	}
	return value.ManualBoundaryMS, nil
}

func (s *TFTHistoryService) StartNewBatch(puuid, mode string, at time.Time) (int64, error) {
	if s == nil || strings.TrimSpace(puuid) == "" || !validTFTMode(mode) {
		return 0, errors.New("TFT 批次参数无效")
	}
	if at.IsZero() {
		at = time.Now()
	}
	boundary := at.UnixMilli()
	path := s.batchBoundaryPath(puuid, mode)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	raw, err := json.Marshal(tftManualBatchBoundary{ManualBoundaryMS: boundary})
	if err != nil {
		return 0, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}

	// A manually started batch begins with no matches from the previous batch.
	historyPath := s.storagePath(puuid, mode)
	historyRaw, readErr := os.ReadFile(historyPath)
	if readErr == nil {
		var history tftStoredHistory
		if err := json.Unmarshal(historyRaw, &history); err != nil {
			return 0, fmt.Errorf("读取当前 TFT 战绩以重置批次失败: %w", err)
		}
		history.Matches = []TFTMatchRecord{}
		history.UpdatedAt = at
		if err := s.save(puuid, history); err != nil {
			return 0, fmt.Errorf("清空上一批次战绩失败: %w", err)
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return 0, readErr
	}
	return boundary, nil
}

// BuildTFTBatchSummary uses the current time as the end of the rolling window.
func BuildTFTBatchSummary(matches []TFTMatchRecord, manualBoundaryMS int64, maxGames, batchGapMin int) TFTBatchSummary {
	return BuildTFTBatchSummaryAt(matches, manualBoundaryMS, maxGames, batchGapMin, time.Now())
}

// BuildTFTBatchSummaryAt keeps only matches started within the configured number
// of minutes before now. The manual boundary remains an additional lower bound.
func BuildTFTBatchSummaryAt(matches []TFTMatchRecord, manualBoundaryMS int64, maxGames, batchGapMin int, now time.Time) TFTBatchSummary {
	if maxGames < 1 {
		maxGames = 5
	}
	if batchGapMin < 1 {
		batchGapMin = 100000
	}
	if now.IsZero() {
		now = time.Now()
	}
	windowStartMS := now.Add(-time.Duration(batchGapMin) * time.Minute).UnixMilli()
	nowMS := now.UnixMilli()

	current := make([]TFTMatchRecord, 0, len(matches))
	for _, match := range matches {
		if match.Placement < 1 || match.Placement > 8 || match.GameStartMS <= 0 {
			continue
		}
		if match.GameStartMS < windowStartMS || match.GameStartMS > nowMS {
			continue
		}
		if manualBoundaryMS > 0 && match.GameStartMS < manualBoundaryMS {
			continue
		}
		current = append(current, match)
	}
	sort.Slice(current, func(i, j int) bool {
		return current[i].GameStartMS > current[j].GameStartMS
	})

	summary := TFTBatchSummary{
		CurrentBatchCount: len(current),
		TotalMatchCount: len(matches),
		ManualBoundaryMS: manualBoundaryMS,
		MaxGames: maxGames,
		BatchGapMin: batchGapMin,
		RecentMatches: make([]TFTMatchRecord, 0, minIntTFT(maxGames, len(current))),
	}
	if len(current) > 0 {
		summary.CurrentBatchStartedAt = current[len(current)-1].GameStartMS
		sum := 0
		for _, match := range current {
			sum += match.Placement
		}
		summary.AveragePlacement = float64(sum) / float64(len(current))
	}
	if len(current) > maxGames {
		current = current[:maxGames]
	}
	summary.RecentMatches = current
	return summary
}

func minIntTFT(a, b int) int {
	if a < b {
		return a
	}
	return b
}
