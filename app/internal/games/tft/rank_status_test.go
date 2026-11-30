package tft

import "testing"

func TestClassifyTFTRankStatus(t *testing.T) {
 tests := []struct {
  name string
  tier string
  want string
 }{
  {"unranked sentinel", "NONE", TFTRankStatusUnranked},
  {"unranked alternate sentinel", "UNRANKED", TFTRankStatusUnranked},
  {"iron", "IRON", TFTRankStatusRanked},
  {"emerald", "EMERALD", TFTRankStatusRanked},
  {"challenger", "CHALLENGER", TFTRankStatusRanked},
  {"missing tier is unknown", "", TFTRankStatusUnknown},
  {"unsupported tier is unknown", "PROVISIONAL", TFTRankStatusUnknown},
 }
 for _, test := range tests {
  t.Run(test.name, func(t *testing.T) {
   got := classifyTFTRankStatus(TFTDiagnosticQueue{Tier: test.tier})
   if got != test.want { t.Fatalf("classifyTFTRankStatus(%q) = %q, want %q", test.tier, got, test.want) }
  })
 }
}

func TestTFTRankStatusPersistsPerMode(t *testing.T) {
 service := NewTFTHistoryService(nil, t.TempDir())
 ranked := tftStoredHistory{Version:1, Mode:"solo", RankStatus:TFTRankStatusRanked, Ranked:TFTDiagnosticQueue{QueueType:"RANKED_TFT", Tier:"GOLD"}}
 unranked := tftStoredHistory{Version:1, Mode:"double_up", RankStatus:TFTRankStatusUnranked, Ranked:TFTDiagnosticQueue{QueueType:"RANKED_TFT_DOUBLE_UP", Tier:"NONE"}}
 if err := service.save("same-account", ranked); err != nil { t.Fatal(err) }
 if err := service.save("same-account", unranked); err != nil { t.Fatal(err) }
 solo, err := service.Snapshot("same-account", "solo")
 if err != nil { t.Fatal(err) }
 doubleUp, err := service.Snapshot("same-account", "double_up")
 if err != nil { t.Fatal(err) }
 if solo.RankStatus != TFTRankStatusRanked || doubleUp.RankStatus != TFTRankStatusUnranked {
  t.Fatalf("rank states crossed modes: solo=%q double_up=%q", solo.RankStatus, doubleUp.RankStatus)
 }
}
