package tft

import "strings"

const (
	TFTQueueModeUnknown  = "unknown"
	TFTQueueModeSolo     = "solo"
	TFTQueueModeDoubleUp = "double_up"
)

// classifyTFTQueueMetadata accepts only the three currently supported
// natural-force queues. Queue IDs and generic gameMode=TFT are never enough.
func classifyTFTQueueMetadata(metadata TFTDiagnosticQueueMetadata) string {
	if metadata.Status != "available" {
		return TFTQueueModeUnknown
	}
	gameMode := strings.ToUpper(strings.TrimSpace(metadata.GameMode))
	if gameMode != "TFT" {
		return TFTQueueModeUnknown
	}

	text := strings.ToLower(strings.Join([]string{metadata.Name, metadata.Description, metadata.QueueType}, " "))
	for _, excluded := range []string{"恭喜发财", "星神", "发条鸟", "pve", "人机", "狂暴", "命运之子"} {
		if strings.Contains(text, strings.ToLower(excluded)) {
			return TFTQueueModeUnknown
		}
	}
	if strings.Contains(text, "双人作战") || strings.Contains(text, "双人排位") || strings.Contains(text, "double up") {
		return TFTQueueModeDoubleUp
	}
	if strings.Contains(text, "自然之力") && (strings.Contains(text, "匹配") || strings.Contains(text, "排位")) {
		return TFTQueueModeSolo
	}
	return TFTQueueModeUnknown
}
