package config

import (
	"fmt"
	"strings"
)

const (
	TFTRankedModeSolo     = "solo"
	TFTModeNormal         = "normal"
	TFTRankedModeDoubleUp = "double_up"
)

type TFTConfig struct {
	RankedMode  string `json:"ranked_mode"`
	MaxGames    int    `json:"max_games"`
	BatchGapMin int    `json:"batch_gap_min"`
}

func DefaultTFTConfig() TFTConfig {
	return TFTConfig{
		RankedMode:  TFTRankedModeSolo,
		MaxGames:    5,
		BatchGapMin: 100000,
	}
}

func (c TFTConfig) Validate() error {
	mode := strings.TrimSpace(c.RankedMode)
	if mode != TFTRankedModeSolo && mode != TFTModeNormal && mode != TFTRankedModeDoubleUp {
		return fmt.Errorf("TFT 模式必须为 %q、%q 或 %q", TFTRankedModeSolo, TFTModeNormal, TFTRankedModeDoubleUp)
	}
	if c.MaxGames < 1 || c.MaxGames > 100 {
		return fmt.Errorf("TFT 最近对局显示数量必须在 1 到 100 之间")
	}
	if c.BatchGapMin < 1 || c.BatchGapMin > 100000 {
		return fmt.Errorf("TFT 批次间隔必须在 1 到 100000 分钟之间")
	}
	return nil
}
