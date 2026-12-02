package lolhex

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
)

type fakeMatchHistoryLCU struct {
	snapshot lcu.Snapshot
	summonerResponses [][]byte
	history []byte
	summonerCalls int
	phase string
}

func (f *fakeMatchHistoryLCU) Snapshot() lcu.Snapshot { return f.snapshot }
func (f *fakeMatchHistoryLCU) GameflowPhase() string { return f.phase }
func (f *fakeMatchHistoryLCU) SubscribeGameflow(buffer int) (<-chan lcu.GameflowEvent,func()) {
	channel:=make(chan lcu.GameflowEvent,buffer)
	return channel,func(){}
}
func (f *fakeMatchHistoryLCU) Get(ctx context.Context,path string)(lcu.HTTPResult,error) {
	if strings.Contains(path,"current-summoner") {
		index:=f.summonerCalls
		f.summonerCalls++
		if index>=len(f.summonerResponses) { index=len(f.summonerResponses)-1 }
		return lcu.HTTPResult{Status:200,Body:f.summonerResponses[index]},nil
	}
	if strings.Contains(path,"/matches?") { return lcu.HTTPResult{Status:200,Body:f.history},nil }
	return lcu.HTTPResult{},errors.New("unexpected LCU path: "+path)
}

func TestMatchHistoryServiceRefreshUsesSharedLCUAndCachesAccount(t *testing.T) {
	store,err:=NewMatchHistoryStore(t.TempDir())
	if err!=nil { t.Fatal(err) }
	client:=&fakeMatchHistoryLCU{
		snapshot:lcu.Snapshot{Available:true},
		summonerResponses:[][]byte{
			[]byte(`{"puuid":"puuid-1","gameName":"玩家","tagLine":"TAG"}`),
			[]byte(`{"puuid":"puuid-1","gameName":"玩家","tagLine":"TAG"}`),
		},
		history:[]byte(`{"platformId":"HN1","games":{"games":[
			{"gameId":123,"gameCreation":1000000,"gameDuration":600,"gameMode":"KIWIARAM","gameType":"MATCHED_GAME",
			 "participants":[{"participantId":1,"championId":22,"stats":{"win":true,"kills":5,"deaths":1,"assists":8}}],
			 "participantIdentities":[{"participantId":1,"player":{"puuid":"puuid-1"}}]}
		]}}`),
		phase:"None",
	}
	service,err:=NewMatchHistoryService(store,client,nil)
	if err!=nil { t.Fatal(err) }
	ok,message,added:=service.Refresh(context.Background())
	if !ok || !added || !strings.Contains(message,"新增 1 局") { t.Fatalf("Refresh() = %v, %q, %v",ok,message,added) }
	snapshot,err:=service.Snapshot()
	if err!=nil { t.Fatal(err) }
	if snapshot.Account!="玩家#TAG" || snapshot.Region!="艾欧尼亚" || len(snapshot.Games)!=1 || snapshot.Games[0].ChampionID!=22 || snapshot.Wins!=1 {
		t.Fatalf("unexpected match bar snapshot: %+v",snapshot)
	}
}

func TestMatchHistoryServiceDiscardsAccountSwitchDuringRefresh(t *testing.T) {
	store,err:=NewMatchHistoryStore(t.TempDir())
	if err!=nil { t.Fatal(err) }
	client:=&fakeMatchHistoryLCU{
		snapshot:lcu.Snapshot{Available:true},
		summonerResponses:[][]byte{
			[]byte(`{"puuid":"old-account","gameName":"旧账号"}`),
			[]byte(`{"puuid":"new-account","gameName":"新账号"}`),
		},
		history:[]byte(`{"platformId":"HN1","games":{"games":[]}}`),
		phase:"None",
	}
	service,err:=NewMatchHistoryService(store,client,nil)
	if err!=nil { t.Fatal(err) }
	ok,_,added:=service.Refresh(context.Background())
	if ok || added { t.Fatalf("account switch should discard refresh: ok=%v added=%v",ok,added) }
	active,err:=store.ActiveAccount()
	if err!=nil { t.Fatal(err) }
	if active.PUUID!="" { t.Fatalf("stale account became active: %+v",active) }
}

type generationSwitchMatchLCU struct {
	*fakeMatchHistoryLCU
	snapshotCalls int
}
func (f *generationSwitchMatchLCU) Snapshot() lcu.Snapshot {
	f.snapshotCalls++
	snapshot:=f.fakeMatchHistoryLCU.snapshot
	if f.snapshotCalls>=3 { snapshot.SessionGeneration++ }
	return snapshot
}

func TestMatchHistoryServiceDiscardsChangedLCUSession(t *testing.T) {
	store,err:=NewMatchHistoryStore(t.TempDir())
	if err!=nil { t.Fatal(err) }
	base:=&fakeMatchHistoryLCU{
		snapshot:lcu.Snapshot{Available:true,SessionGeneration:10},
		summonerResponses:[][]byte{
			[]byte(`{"puuid":"puuid-1","gameName":"玩家"}`),
			[]byte(`{"puuid":"puuid-1","gameName":"玩家"}`),
		},
		history:[]byte(`{"platformId":"HN1","games":{"games":[]}}`),
		phase:"None",
	}
	client:=&generationSwitchMatchLCU{fakeMatchHistoryLCU:base}
	service,err:=NewMatchHistoryService(store,client,nil)
	if err!=nil { t.Fatal(err) }
	ok,_,added:=service.Refresh(context.Background())
	if ok||added { t.Fatalf("changed LCU session should discard refresh: ok=%v added=%v",ok,added) }
	active,err:=store.ActiveAccount()
	if err!=nil { t.Fatal(err) }
	if active.PUUID!="" { t.Fatalf("account cache was committed across LCU session change: %+v",active) }
}

func TestMatchHistoryServiceConsumesSharedLobbyCountWithoutLCURequest(t *testing.T) {
	store,err:=NewMatchHistoryStore(t.TempDir())
	if err!=nil { t.Fatal(err) }
	count:=4
	client:=&fakeMatchHistoryLCU{snapshot:lcu.Snapshot{Available:true,LobbyMemberCount:&count},phase:"Lobby"}
	service,err:=NewMatchHistoryService(store,client,nil)
	if err!=nil { t.Fatal(err) }
	service.refreshLobbyCount()
	if got:=service.LobbyMemberCount();got==nil||*got!=4 { t.Fatalf("shared lobby count not consumed: %v",got) }
	if client.summonerCalls!=0 { t.Fatalf("lobby count triggered unexpected LCU requests: %d",client.summonerCalls) }
	client.snapshot.LobbyMemberCount=nil
	service.refreshLobbyCount()
	if got:=service.LobbyMemberCount();got!=nil { t.Fatalf("stale lobby count was not cleared: %d",*got) }
}
