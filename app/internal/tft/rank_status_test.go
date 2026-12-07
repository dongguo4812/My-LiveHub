package tft

import "testing"

func TestClassifyTFTRankStatus(t *testing.T) {
 tests := []struct {
  name string
  queue TFTRankedQueue
  want string
 }{
  {"unranked sentinel takes precedence", TFTRankedQueue{Tier:"NONE", IsProvisional:true}, TFTRankStatusUnranked},
  {"unranked alternate sentinel", TFTRankedQueue{Tier:"UNRANKED"}, TFTRankStatusUnranked},
  {"iron takes precedence over provisional", TFTRankedQueue{Tier:"IRON", IsProvisional:true}, TFTRankStatusRanked},
  {"emerald", TFTRankedQueue{Tier:"EMERALD"}, TFTRankStatusRanked},
  {"challenger", TFTRankedQueue{Tier:"CHALLENGER"}, TFTRankStatusRanked},
  {"empty tier with provisional", TFTRankedQueue{IsProvisional:true, ProvisionalGamesRemaining:5}, TFTRankStatusProvisional},
  {"empty tier without provisional is unknown", TFTRankedQueue{IsProvisional:false}, TFTRankStatusUnknown},
  {"unsupported non-empty tier remains unknown", TFTRankedQueue{Tier:"PROVISIONAL", IsProvisional:true}, TFTRankStatusUnknown},
 }
 for _, test := range tests {
  t.Run(test.name, func(t *testing.T) {
   got := classifyTFTRankStatus(test.queue)
   if got != test.want { t.Fatalf("classifyTFTRankStatus(%+v) = %q, want %q", test.queue, got, test.want) }
  })
 }
}

func TestTFTRankStatusPersistsPerMode(t *testing.T) {
 service := NewTFTHistoryService(nil, t.TempDir())
 ranked := tftStoredHistory{Version:1, Mode:"solo", RankStatus:TFTRankStatusRanked, Ranked:TFTRankedQueue{QueueType:"RANKED_TFT", Tier:"GOLD"}}
 unranked := tftStoredHistory{Version:1, Mode:"double_up", RankStatus:TFTRankStatusUnranked, Ranked:TFTRankedQueue{QueueType:"RANKED_TFT_DOUBLE_UP", Tier:"NONE"}}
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
