package config

import "testing"

func TestDefaultTFTConfigIsValid(t *testing.T) {
	cfg := DefaultTFTConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default TFT config is invalid: %v", err)
	}
	if cfg.RankedMode != TFTRankedModeSolo || cfg.MaxGames != 5 || cfg.BatchGapMin != 100000 {
		t.Fatalf("unexpected TFT defaults: %+v", cfg)
	}
}

func TestTFTConfigRejectsUnsupportedRankedMode(t *testing.T) {
	cfg := DefaultTFTConfig()
	cfg.RankedMode = "turbo"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected unsupported ranked mode to fail validation")
	}
}

func TestTFTConfigValidatesDisplayCountAndBatchGap(t *testing.T) {
	tests := []struct {
		name string
		edit func(*TFTConfig)
	}{
		{name: "zero games", edit: func(c *TFTConfig) { c.MaxGames = 0 }},
		{name: "too many games", edit: func(c *TFTConfig) { c.MaxGames = 101 }},
		{name: "zero batch gap", edit: func(c *TFTConfig) { c.BatchGapMin = 0 }},
		{name: "too large batch gap", edit: func(c *TFTConfig) { c.BatchGapMin = 100001 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultTFTConfig()
			tt.edit(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("expected invalid TFT configuration to fail")
			}
		})
	}
}

func TestTFTConfigAcceptsBothRankedModes(t *testing.T) {
	for _, mode := range []string{TFTRankedModeSolo, TFTModeNormal, TFTRankedModeDoubleUp} {
		cfg := DefaultTFTConfig()
		cfg.RankedMode = mode
		if err := cfg.Validate(); err != nil {
			t.Errorf("mode %q should be valid: %v", mode, err)
		}
	}
}
