package tft

import "testing"

func TestClassifyTFTQueueMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata TFTQueueMetadata
		want     string
	}{
		{"natural force matchmaking legacy exact name", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "自然之力匹配（BETA）"}, TFTQueueModeSolo},
		{"natural force matchmaking observed CN metadata", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "云顶之弈（自然之力 匹配 BETA测试）", Description: "自然之力 匹配(BETA)"}, TFTQueueModeSolo},
		{"observed name with different description", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "云顶之弈（自然之力 匹配 BETA测试）", Description: "其他模式"}, TFTQueueModeUnknown},
		{"natural force ranked", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "自然之力排位"}, TFTQueueModeSolo},
		{"double up", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "双人作战"}, TFTQueueModeDoubleUp},
		{"fortune special", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "云顶之弈 (英雄联盟传奇 恭喜发财)"}, TFTQueueModeUnknown},
		{"star god special", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "星神 匹配"}, TFTQueueModeUnknown},
		{"PVE", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "发条鸟的试炼 (BETA)"}, TFTQueueModeUnknown},
		{"unknown standard label", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "云顶之弈 标准模式"}, TFTQueueModeUnknown},
		{"wrong game mode", TFTQueueMetadata{Status: "available", GameMode: "CLASSIC", Name: "自然之力 排位"}, TFTQueueModeUnknown},
		{"metadata unavailable", TFTQueueMetadata{Status: "failed", GameMode: "TFT", Name: "自然之力匹配（BETA）"}, TFTQueueModeUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyTFTQueueMetadata(test.metadata); got != test.want {
				t.Fatalf("classifyTFTQueueMetadata() = %q, want %q", got, test.want)
			}
		})
	}
}


func TestClassifyTFTQueueMetadataRequiresExplicitAvailability(t *testing.T) {
	base := TFTQueueMetadata{Status:"available",GameMode:"TFT",Name:"自然之力匹配（BETA）"}
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeUnknown { t.Fatalf("missing availability must be unknown, got %q", got) }
	base.QueueAvailability = "Disabled"
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeUnknown { t.Fatalf("disabled queue must be unknown, got %q", got) }
	base.QueueAvailability = "Available"
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeSolo { t.Fatalf("available queue should classify, got %q", got) }
}
