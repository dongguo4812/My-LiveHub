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
	TFTQueueModeNormal   = "normal"
	TFTQueueModeDoubleUp = "double_up"
)

// classifyTFTQueueID uses the stable queue IDs carried by each LCU match record.
// This avoids dropping valid history when the client's queue-metadata endpoint
// is unavailable or returns a localized/incomplete response.
func classifyTFTQueueID(queueID string) string {
	switch strings.TrimSpace(queueID) {
	case "1090":
		return TFTQueueModeNormal
	case "1100":
		return TFTQueueModeSolo
	case "1150", "1160":
		return TFTQueueModeDoubleUp
	default:
		return TFTQueueModeUnknown
	}
}

// classifyTFTQueueMetadata identifies the historical game mode. QueueAvailability
// describes whether a queue can be entered now; it must not exclude completed
// games from a queue that has since been disabled or rotated out.
func classifyTFTQueueMetadata(metadata TFTQueueMetadata) string {
	if metadata.Status != "available" {
		return TFTQueueModeUnknown
	}

	// QueueType is the authoritative discriminator for known TFT queues.
	// Some LCU queue metadata responses omit GameMode; requiring it before
	// checking QueueType silently discarded valid ranked history.
	gameMode := strings.ToUpper(strings.TrimSpace(metadata.GameMode))
	if gameMode != "" && gameMode != "TFT" {
		return TFTQueueModeUnknown
	}
	queueType := strings.ToUpper(strings.TrimSpace(metadata.QueueType))
	switch queueType {
	case "NORMAL_TFT":
		return TFTQueueModeNormal
	case "RANKED_TFT":
		return TFTQueueModeSolo
	case "RANKED_TFT_DOUBLE_UP":
		return TFTQueueModeDoubleUp
	}
	if gameMode != "TFT" {
		return TFTQueueModeUnknown
	}
	name := strings.TrimSpace(metadata.Name)
	description := strings.TrimSpace(metadata.Description)
	if name == "云顶之弈（自然之力 匹配 BETA测试）" && description == "自然之力 匹配(BETA)" {
		return TFTQueueModeNormal
	}

	switch name {
	case "自然之力匹配（BETA）":
		return TFTQueueModeNormal
	case "自然之力排位":
		return TFTQueueModeSolo
	case "双人作战":
		return TFTQueueModeDoubleUp
	default:
		return TFTQueueModeUnknown
	}
}
