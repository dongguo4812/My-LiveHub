package lolhex

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func testHistoryStore(t *testing.T) *MatchHistoryStore {
	t.Helper()
	store, err := NewMatchHistoryStore(t.TempDir())
	if err != nil { t.Fatal(err) }
	return store
}

func TestMatchHistoryMergeDeduplicatesAndSeparatesAccounts(t *testing.T) {
	store := testHistoryStore(t)
	payload := []byte(`{
		"platformId":"HN1",
		"games":{"games":[
			{"gameId":101,"gameCreation":1000000,"gameDuration":600,"gameMode":"KIWIARAM","gameType":"MATCHED_GAME","queueId":450,
			 "participants":[{"participantId":1,"championId":11,"stats":{"win":true,"gameEndedInEarlySurrender":false,"kills":7,"deaths":2,"assists":9}}],
			 "participantIdentities":[{"participantId":1,"player":{"puuid":"puuid-one"}}]}
		]}
	}`)
	cache, added, err := store.MergeHistory("puuid-one", "玩家#TAG", payload)
	if err != nil { t.Fatal(err) }
	if added != 1 || len(cache.Matches) != 1 { t.Fatalf("first merge added=%d cache=%+v", added, cache) }
	record := cache.Matches[0]
	if record.GameID != "101" || record.ChampionID != 11 || !record.Win || record.Kills != 7 || record.EndMS != 1600000 {
		t.Fatalf("parsed match record is incorrect: %+v", record)
	}
	_, added, err = store.MergeHistory("puuid-one", "玩家#TAG", payload)
	if err != nil { t.Fatal(err) }
	if added != 0 { t.Fatalf("duplicate response added %d matches", added) }
	other, err := store.LoadAccount("puuid-two")
	if err != nil { t.Fatal(err) }
	if len(other.Matches) != 0 || other.PUUID != "puuid-two" { t.Fatalf("account cache leaked: %+v", other) }
	active, err := store.ActiveAccount()
	if err != nil { t.Fatal(err) }
	if active.PUUID != "puuid-one" || active.Platform != "HN1" { t.Fatalf("active account pointer incorrect: %+v", active) }
}

func TestMatchHistoryStoreCapsAccountCacheAt100(t *testing.T) {
	store := testHistoryStore(t)
	cache := AccountMatchCache{PUUID:"puuid", Matches:make([]MatchRecord, 105)}
	for i := range cache.Matches {
		cache.Matches[i] = MatchRecord{GameID:json.Number(string(rune('1'+i))).String(), StartMS:int64(i)}
	}
	path, err := store.accountPath("puuid")
	if err != nil { t.Fatal(err) }
	if err := writeHexJSON(path, cache); err != nil { t.Fatal(err) }
	payload := []byte(`{"platformId":"HN1","games":{"games":[
		{"gameId":999,"gameCreation":999999,"gameDuration":100,"gameMode":"KIWIARAM","gameType":"MATCHED_GAME",
		 "participants":[{"participantId":1,"championId":1,"stats":{}}],
		 "participantIdentities":[{"participantId":1,"player":{"puuid":"puuid"}}]}
	]}}`)
	merged, added, err := store.MergeHistory("puuid", "account", payload)
	if err != nil { t.Fatal(err) }
	if added != 1 || len(merged.Matches) != matchCacheLimit { t.Fatalf("cache count=%d added=%d", len(merged.Matches), added) }
}

func TestMatchHistorySnapshotFiltersModeBatchRemakesAndBoundary(t *testing.T) {
	store := testHistoryStore(t)
	cache := AccountMatchCache{
		PUUID:"p", Account:"A#B", Platform:"HN1", ManualBoundaryMS:200000,
		Matches: []MatchRecord{
			{GameID:"1",StartMS:100000,EndMS:160000,GameMode:"KIWIARAM",GameType:"MATCHED_GAME",Win:true},
			{GameID:"2",StartMS:200000,EndMS:260000,GameMode:"KIWIARAM",GameType:"MATCHED_GAME",Win:true},
			{GameID:"3",StartMS:300000,EndMS:360000,GameMode:"KIWIARAM",GameType:"MATCHED_GAME",Win:false,Remake:true},
			{GameID:"4",StartMS:500000,EndMS:560000,GameMode:"CLASSIC",GameType:"MATCHED_GAME",Win:false},
		},
	}
	path, err := store.accountPath("p")
	if err != nil { t.Fatal(err) }
	if err := writeHexJSON(path, cache); err != nil { t.Fatal(err) }
	activePath := filepath.Join(store.dataDir,"bar_active_account.json")
	if err := writeHexJSON(activePath, ActiveMatchAccount{PUUID:"p",Account:"A#B",Platform:"HN1"}); err != nil { t.Fatal(err) }

	snapshot, err := store.Snapshot(BarConfig{MaxGames:5,ModeFilter:1,BatchGapMin:100000,ShowLobbyMemberCount:true},nil,"ready",false)
	if err != nil { t.Fatal(err) }
	if len(snapshot.Games) != 1 || snapshot.Games[0].GameID != "2" || snapshot.Wins != 1 || snapshot.Losses != 0 || snapshot.Region != "艾欧尼亚" {
		t.Fatalf("mode/boundary/remake snapshot incorrect: %+v", snapshot)
	}
	all, err := store.Snapshot(BarConfig{MaxGames:5,ModeFilter:2,BatchGapMin:1,ShowLobbyMemberCount:false},nil,"ready",false)
	if err != nil { t.Fatal(err) }
	if len(all.Games) != 1 || all.Games[0].GameID != "4" {
		t.Fatalf("latest batch selection incorrect: %+v", all.Games)
	}
}

func TestBarConfigDefaultsAndBounds(t *testing.T) {
	config := (BarConfig{}).Normalized()
	if config.MaxGames != 5 || config.ModeFilter != 1 || config.BatchGapMin != 100000 {
		t.Fatalf("default bar config incorrect: %+v", config)
	}
	config = (BarConfig{MaxGames:200,ModeFilter:7,BatchGapMin:0}).Normalized()
	if config.MaxGames != 100 || config.ModeFilter != 1 || config.BatchGapMin != 100000 {
		t.Fatalf("bar config bounds incorrect: %+v", config)
	}
}
