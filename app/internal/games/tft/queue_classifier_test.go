package tft

import "testing"

func TestClassifyTFTQueueMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata TFTQueueMetadata
		want     string
	}{
		{"natural force matchmaking legacy exact name", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "自然之力匹配（BETA）"}, TFTQueueModeNormal},
		{"natural force matchmaking observed CN metadata", TFTQueueMetadata{Status: "available", QueueAvailability: "Available", GameMode: "TFT", Name: "云顶之弈（自然之力 匹配 BETA测试）", Description: "自然之力 匹配(BETA)"}, TFTQueueModeNormal},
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


func TestClassifyTFTQueueMetadataAcceptsKnownQueueTypeWithoutGameMode(t *testing.T) {
	tests := []struct {
		name string
		queueType string
		want string
	}{
		{"ranked solo", "RANKED_TFT", TFTQueueModeSolo},
		{"normal matchmaking", "NORMAL_TFT", TFTQueueModeNormal},
		{"ranked double up", "RANKED_TFT_DOUBLE_UP", TFTQueueModeDoubleUp},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := classifyTFTQueueMetadata(TFTQueueMetadata{Status:"available", QueueType:test.queueType})
			if got != test.want {
				t.Fatalf("known queue type without GameMode classified as %q, want %q", got, test.want)
			}
		})
	}
}

func TestClassifyTFTQueueMetadataIncludesHistoricalRankedQueuesEvenWhenDisabled(t *testing.T) {
	base := TFTQueueMetadata{Status:"available",GameMode:"TFT",QueueType:"RANKED_TFT",QueueAvailability:"Disabled"}
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeSolo { t.Fatalf("disabled historical ranked queue should remain in solo history, got %q", got) }
	base.QueueType = "NORMAL_TFT"; if got := classifyTFTQueueMetadata(base); got != TFTQueueModeNormal { t.Fatalf("normal queue should remain in normal history, got %q", got) }; base.QueueType = "RANKED_TFT_DOUBLE_UP"
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeDoubleUp { t.Fatalf("disabled historical double-up queue should remain in double-up history, got %q", got) }
}

func TestClassifyTFTQueueMetadataStillRequiresTFTGameMode(t *testing.T) {
	base := TFTQueueMetadata{Status:"available",GameMode:"CLASSIC",QueueType:"RANKED_TFT"}
	if got := classifyTFTQueueMetadata(base); got != TFTQueueModeUnknown { t.Fatalf("non-TFT game mode must remain excluded, got %q", got) }
}

func TestClassifyTFTQueueID(t *testing.T) {
	tests := []struct { queueID, want string }{
		{"1090", TFTQueueModeNormal},
		{"1100", TFTQueueModeSolo},
		{"1150", TFTQueueModeDoubleUp},
		{"1160", TFTQueueModeDoubleUp},
		{"1130", TFTQueueModeUnknown},
		{"1220", TFTQueueModeUnknown},
		{"9999", TFTQueueModeUnknown},
	}
	for _, test := range tests {
		t.Run(test.queueID, func(t *testing.T) {
			if got := classifyTFTQueueID(test.queueID); got != test.want {
				t.Fatalf("classifyTFTQueueID(%q) = %q, want %q", test.queueID, got, test.want)
			}
		})
	}
}
