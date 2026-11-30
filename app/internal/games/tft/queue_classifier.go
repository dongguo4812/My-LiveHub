package tft

import "strings"

const (
	TFTQueueModeUnknown  = "unknown"
	TFTQueueModeSolo     = "solo"
	TFTQueueModeDoubleUp = "double_up"
)

// classifyTFTQueueMetadata is intentionally an exact-name allowlist.
// Queue IDs, generic TFT gameMode values, descriptions, and fuzzy text matches
// are not sufficient evidence to include a match in ranked statistics.
func classifyTFTQueueMetadata(metadata TFTDiagnosticQueueMetadata) string {
	if metadata.Status != "available" || strings.ToUpper(strings.TrimSpace(metadata.GameMode)) != "TFT" {
		return TFTQueueModeUnknown
	}
	switch strings.TrimSpace(metadata.Name) {
	case "自然之力匹配（BETA）", "自然之力排位":
		return TFTQueueModeSolo
	case "双人作战":
		return TFTQueueModeDoubleUp
	default:
		return TFTQueueModeUnknown
	}
}
