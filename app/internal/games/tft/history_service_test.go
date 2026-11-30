package tft

import (
 "fmt"
 "context"
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
 "testing"
 "github.com/dongguo4812/My-LiveHub/app/internal/games/lcu"
)

func TestShouldFallbackTFTToLCUWhenSGPReturnsNoMatches(t *testing.T) {
 if !shouldFallbackTFTToLCU(nil,nil) { t.Fatal("empty successful SGP response must try the LCU PUUID history endpoint") }
 if !shouldFallbackTFTToLCU(nil,errors.New("SGP unavailable")) { t.Fatal("SGP error must try LCU fallback") }
 if shouldFallbackTFTToLCU([]TFTMatchRecord{{MatchID:"sgp-match"}},nil) { t.Fatal("non-empty SGP history should remain the primary source") }
}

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
 normal:=tftStoredHistory{Version:1,Mode:"normal",Source:"sgp",Matches:[]TFTMatchRecord{{MatchID:"normal-match",Placement:3}}}
 second:=tftStoredHistory{Version:1,Mode:"double_up",Source:"lcu",Matches:[]TFTMatchRecord{{MatchID:"double-match",Placement:2}}}
 if err:=service.save("account-a",first);err!=nil{t.Fatal(err)}
 if err:=service.save("account-a",normal);err!=nil{t.Fatal(err)}
 if err:=service.save("account-a",second);err!=nil{t.Fatal(err)}
 if err:=service.save("account-b",first);err!=nil{t.Fatal(err)}
 got,err:=service.Snapshot("account-a","solo");if err!=nil{t.Fatal(err)}
 if len(got.Matches)!=1||got.Matches[0].MatchID!="solo-match"{t.Fatalf("solo history crossed modes: %#v",got)}
 got,err=service.Snapshot("account-a","normal");if err!=nil{t.Fatal(err)}
 if len(got.Matches)!=1||got.Matches[0].MatchID!="normal-match"{t.Fatalf("normal history crossed modes: %#v",got)}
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


func TestFilterTFTMatchesSkipsUnknownQueueWithoutDroppingConfirmedMatches(t *testing.T) {
	matches := []TFTMatchRecord{{MatchID:"unknown",QueueID:"9001",Placement:1},{MatchID:"confirmed",QueueID:"1090",Placement:2},{MatchID:"special",QueueID:"9002",Placement:3}}
	filtered, err := filterTFTMatchesByQueueMode(context.Background(), matches, TFTQueueModeNormal,
		func(_ context.Context, queueID string) (TFTQueueMetadata, error) {
			switch queueID {
			case "9001": return TFTQueueMetadata{}, errors.New("metadata unavailable")
			case "1090": return TFTQueueMetadata{Status:"available",QueueAvailability:"Available",GameMode:"TFT",Name:"自然之力匹配（BETA）"}, nil
			case "9002": return TFTQueueMetadata{Status:"available",QueueAvailability:"Available",GameMode:"TFT",Name:"恭喜发财"}, nil
			default: return TFTQueueMetadata{}, errors.New("unexpected queue")
			}
		})
	if err != nil { t.Fatalf("unknown queue must not fail the refresh: %v", err) }
	if len(filtered) != 1 || filtered[0].MatchID != "confirmed" { t.Fatalf("only confirmed match should remain: %#v", filtered) }
}

func TestResolveTFTSGPConnectionUsesLeagueSessionAndLeagueEdge(t *testing.T) {
 calls:=[]string{}
 get:=func(_ context.Context,path string)(lcu.HTTPResult,error){
  calls=append(calls,path)
  switch path {
  case "/lol-league-session/v1/league-session-token":
   return lcu.HTTPResult{Status:200,Body:[]byte(`"league-session-token"`)},nil
  case "/lol-client-config/v3/client-config/lol.client_settings.league_edge.url":
   return lcu.HTTPResult{Status:200,Body:[]byte(`"https://sgp.example.qq.com"`)},nil
  default:
   t.Fatalf("unexpected legacy SGP request: %s",path)
   return lcu.HTTPResult{},errors.New("unexpected request")
  }
 }
 token,base,err:=resolveTFTSGPConnection(context.Background(),get)
 if err!=nil{t.Fatal(err)}
 if token!="league-session-token"||base!="https://sgp.example.qq.com"{t.Fatalf("unexpected SGP connection: token=%q base=%q",token,base)}
 if len(calls)!=2||calls[0]!="/lol-league-session/v1/league-session-token"||calls[1]!="/lol-client-config/v3/client-config/lol.client_settings.league_edge.url"{t.Fatalf("unexpected endpoint order: %#v",calls)}
}
func TestResolveTFTSGPConnectionFallsBackToLegacyRouteOnly(t *testing.T) {
 calls:=[]string{}
 get:=func(_ context.Context,path string)(lcu.HTTPResult,error){
  calls=append(calls,path)
  switch path {
  case "/lol-league-session/v1/league-session-token":
   return lcu.HTTPResult{Status:200,Body:[]byte(`"league-session-token"`)},nil
  case "/lol-client-config/v3/client-config/lol.client_settings.league_edge.url":
   return lcu.HTTPResult{Status:404},errors.New("not found")
  case "/client-config/v2/namespace/lol.client_settings":
   return lcu.HTTPResult{Status:200,Body:[]byte(`{"lol":{"client_settings":{"league_edge":{"url":"https://legacy-edge.example.qq.com"}}}}`)},nil
  default:
   t.Fatalf("unexpected SGP request: %s",path)
   return lcu.HTTPResult{},errors.New("unexpected request")
  }
 }
 token,base,err:=resolveTFTSGPConnection(context.Background(),get)
 if err!=nil{t.Fatal(err)}
 if token!="league-session-token"||base!="https://legacy-edge.example.qq.com"{t.Fatalf("unexpected fallback: token=%q base=%q",token,base)}
 if len(calls)!=3{t.Fatalf("expected only route fallback after new token endpoint: %#v",calls)}
}

func TestLimitTFTHistoryKeepsNewest100AndDeduplicates(t *testing.T) {
 matches:=make([]TFTMatchRecord,0,121)
 for i:=0;i<120;i++ { matches=append(matches,TFTMatchRecord{MatchID:fmt.Sprintf("match-%03d",i),GameStartMS:int64(i)}) }
 matches=append(matches,TFTMatchRecord{MatchID:"match-119",GameStartMS:119})
 got:=limitTFTHistory(matches)
 if len(got)!=100 { t.Fatalf("expected 100 saved matches, got %d",len(got)) }
 if got[0].MatchID!="match-119" || got[len(got)-1].MatchID!="match-020" { t.Fatalf("history is not newest-first: first=%q last=%q",got[0].MatchID,got[len(got)-1].MatchID) }
}
func TestTFTHistorySnapshotTrimsLegacyRecordsTo100(t *testing.T) {
 root:=t.TempDir()
 service:=NewTFTHistoryService(nil,root)
 puuid:="legacy-account"
 matches:=make([]TFTMatchRecord,0,125)
 for i:=0;i<125;i++ { matches=append(matches,TFTMatchRecord{MatchID:fmt.Sprintf("legacy-%03d",i),GameStartMS:int64(i)}) }
 raw,err:=json.Marshal(tftStoredHistory{Version:1,Mode:"solo",Matches:matches})
 if err!=nil { t.Fatal(err) }
 path:=service.storagePath(puuid,"solo")
 if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil { t.Fatal(err) }
 if err:=os.WriteFile(path,raw,0600);err!=nil { t.Fatal(err) }
 snapshot,err:=service.Snapshot(puuid,"solo")
 if err!=nil { t.Fatal(err) }
 if len(snapshot.Matches)!=100 || snapshot.Matches[0].MatchID!="legacy-124" { t.Fatalf("unexpected trimmed snapshot: count=%d first=%v",len(snapshot.Matches),snapshot.Matches[0]) }
 saved,err:=os.ReadFile(path);if err!=nil { t.Fatal(err) }
 var stored tftStoredHistory
 if err:=json.Unmarshal(saved,&stored);err!=nil { t.Fatal(err) }
 if len(stored.Matches)!=100 { t.Fatalf("legacy file was not rewritten to 100 matches: %d",len(stored.Matches)) }
}
