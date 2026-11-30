package tft

import "strings"

type TFTQueueMetadata struct {
 QueueID string `json:"queue_id"`
 QueueType string `json:"queue_type,omitempty"`
 Status string `json:"status"`
 Name string `json:"name,omitempty"`
 Description string `json:"description,omitempty"`
 GameMode string `json:"game_mode,omitempty"`
 QueueAvailability string `json:"queue_availability,omitempty"`
}

const (
	TFTQueueModeUnknown  = "unknown"
	TFTQueueModeSolo     = "solo"
	TFTQueueModeDoubleUp = "double_up"
)

// classifyTFTQueueMetadata uses an exact allowlist of observed queue labels.
// Queue IDs, generic TFT gameMode values, and fuzzy text matches are not
// sufficient evidence to include a match in ranked statistics.
func classifyTFTQueueMetadata(metadata TFTQueueMetadata) string {
	if metadata.Status != "available" || !strings.EqualFold(strings.TrimSpace(metadata.QueueAvailability), "available") ||
		strings.ToUpper(strings.TrimSpace(metadata.GameMode)) != "TFT" {
		return TFTQueueModeUnknown
	}

	queueType := strings.ToUpper(strings.TrimSpace(metadata.QueueType))
	if queueType == "NORMAL_TFT" || queueType == "RANKED_TFT" {
		return TFTQueueModeSolo
	}
	name := strings.TrimSpace(metadata.Name)
	description := strings.TrimSpace(metadata.Description)
	if name == "云顶之弈（自然之力 匹配 BETA测试）" && description == "自然之力 匹配(BETA)" {
		return TFTQueueModeSolo
	}

	switch name {
	case "自然之力匹配（BETA）", "自然之力排位":
		return TFTQueueModeSolo
	case "双人作战":
		return TFTQueueModeDoubleUp
	default:
		return TFTQueueModeUnknown
	}
}
