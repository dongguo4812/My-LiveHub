package tft

import (
 "encoding/json"
 "os"
 "path/filepath"
 "testing"
)

func TestParseTFTMatchRecordsUsesPUUIDAndValidPlacement(t *testing.T) {
 const puuid="current-account"
 value:=map[string]any{"games":[]any{
  map[string]any{"json":map[string]any{"gameId":"match-1","gameCreation":float64(1796000627125),"game_length":float64(1800),"queueId":float64(1090),"participants":[]any{
   map[string]any{"puuid":"other-account","placement":float64(1)},
   map[string]any{"puuid":puuid,"placement":float64(3),"augments":[]any{"TFT16_Augment_TestOne","TFT16_Augment_TestTwo"}},
  }}},
  map[string]any{"json":map[string]any{"gameId":"match-2","participants":[]any{map[string]any{"puuid":puuid,"placement":float64(9)}}}},
 }}
 matches:=parseTFTMatchRecords(value,puuid)
 if len(matches)!=1 || matches[0].MatchID!="match-1" || matches[0].Placement!=3 || matches[0].QueueID!="1090" || len(matches[0].Augments)!=2 || matches[0].Augments[0]!="TFT16_Augment_TestOne" {
  t.Fatalf("unexpected parsed TFT matches: %#v",matches)
 }
}

func TestTFTHistoryStorageSeparatesPUUIDAndMode(t *testing.T) {
 root:=t.TempDir()
 service:=NewTFTHistoryService(nil,root)
 first:=tftStoredHistory{Version:1,Mode:"solo",Source:"sgp",Matches:[]TFTMatchRecord{{MatchID:"solo-match",Placement:1}}}
 second:=tftStoredHistory{Version:1,Mode:"double_up",Source:"lcu",Matches:[]TFTMatchRecord{{MatchID:"double-match",Placement:2}}}
 if err:=service.save("account-a",first);err!=nil{t.Fatal(err)}
 if err:=service.save("account-a",second);err!=nil{t.Fatal(err)}
 if err:=service.save("account-b",first);err!=nil{t.Fatal(err)}
 got,err:=service.Snapshot("account-a","solo");if err!=nil{t.Fatal(err)}
 if len(got.Matches)!=1||got.Matches[0].MatchID!="solo-match"{t.Fatalf("solo history crossed modes: %#v",got)}
 got,err=service.Snapshot("account-a","double_up");if err!=nil{t.Fatal(err)}
 if len(got.Matches)!=1||got.Matches[0].MatchID!="double-match"{t.Fatalf("double-up history missing: %#v",got)}
 got,err=service.Snapshot("account-b","solo");if err!=nil{t.Fatal(err)}
 if len(got.Matches)!=1||got.Matches[0].MatchID!="solo-match"{t.Fatalf("account history missing: %#v",got)}
 if _,err=os.Stat(filepath.Join(root,"account-a","solo.json"));!os.IsNotExist(err){t.Fatal("raw PUUID must not be used as a directory name")}
}

func TestTFTHistorySnapshotRejectsInvalidModeAndEmptyPUUID(t *testing.T) {
 service:=NewTFTHistoryService(nil,t.TempDir())
 if _,err:=service.Snapshot("puuid","ranked");err==nil{t.Fatal("invalid mode should be rejected")}
 if _,err:=service.Snapshot("","solo");err==nil{t.Fatal("empty PUUID should be rejected")}
}

func TestStoredHistoryIsValidJSON(t *testing.T) {
 raw,err:=json.Marshal(tftStoredHistory{Version:1,Mode:"solo",Matches:[]TFTMatchRecord{}})
 if err!=nil{t.Fatal(err)}
 var decoded tftStoredHistory
 if err=json.Unmarshal(raw,&decoded);err!=nil{t.Fatal(err)}
 if decoded.Mode!="solo"{t.Fatalf("unexpected mode %q",decoded.Mode)}
}
