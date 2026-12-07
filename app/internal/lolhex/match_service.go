package lolhex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const (
	barIdleRefreshInterval = 30 * time.Second
	barChaseWindow = 5 * time.Minute
	barChaseRefreshInterval = 5 * time.Second
	barLobbyRefreshInterval = 5 * time.Second
)

type MatchHistoryLCU interface {
	Snapshot() lcu.Snapshot
	Get(context.Context, string) (lcu.HTTPResult, error)
	GameflowPhase() string
	SubscribeGameflow(int) (<-chan lcu.GameflowEvent, func())
}

type MatchHistoryService struct {
	store *MatchHistoryStore
	lcu MatchHistoryLCU
	logger logging.Logger

	mu sync.RWMutex
	ctx context.Context
	cancel context.CancelFunc
	workerDone chan struct{}
	lobbyDone chan struct{}
	busy bool
	message string
	lobbyMemberCount *int
	lobbySubscribers map[chan *int]struct{}
	newMatches chan struct{}
}

func NewMatchHistoryService(store *MatchHistoryStore, client MatchHistoryLCU, logger logging.Logger) (*MatchHistoryService, error) {
	if store == nil || client == nil {
		return nil, errors.New("LOL match history service requires cache store and shared LCU service")
	}
	if logger == nil { logger = logging.NewModuleLogger(nil, "lolhex") }
	return &MatchHistoryService{store:store,lcu:client,logger:logger,message:"等待英雄联盟客户端",lobbySubscribers:make(map[chan *int]struct{}),newMatches:make(chan struct{},1)},nil
}

func (s *MatchHistoryService) Start(parent context.Context) error {
	if s == nil || parent == nil { return errors.New("LOL match history startup context unavailable") }
	if err:=parent.Err();err!=nil{return err}
	s.mu.Lock()
	if s.cancel != nil { s.mu.Unlock(); return nil }
	ctx,cancel:=context.WithCancel(context.WithoutCancel(parent))
	s.ctx,s.cancel=ctx,cancel
	s.workerDone=make(chan struct{})
	s.lobbyDone=make(chan struct{})
	workerDone,lobbyDone:=s.workerDone,s.lobbyDone
	s.mu.Unlock()
	go s.autoRefreshWorker(ctx,workerDone)
	go s.watchLobby(ctx,lobbyDone)
	return nil
}

func (s *MatchHistoryService) Stop(ctx context.Context) error {
	if s == nil { return nil }
	if ctx == nil { return errors.New("match history shutdown context required") }
	s.mu.Lock()
	cancel,workerDone,lobbyDone:=s.cancel,s.workerDone,s.lobbyDone
	if cancel == nil { s.mu.Unlock(); return nil }
	cancel()
	s.mu.Unlock()
	var stopErr error
	select { case <-workerDone: case <-ctx.Done(): stopErr=errors.Join(stopErr,ctx.Err()) }
	select { case <-lobbyDone: case <-ctx.Done(): stopErr=errors.Join(stopErr,ctx.Err()) }
	if stopErr==nil {
		s.mu.Lock()
		s.ctx,s.cancel,s.workerDone,s.lobbyDone=nil,nil,nil,nil
		for subscriber:=range s.lobbySubscribers { delete(s.lobbySubscribers,subscriber);close(subscriber) }
		s.lobbyMemberCount=nil
		s.mu.Unlock()
	}
	return stopErr
}

func (s *MatchHistoryService) Refresh(ctx context.Context) (bool,string,bool) { return s.refresh(ctx,true) }

func (s *MatchHistoryService) refresh(ctx context.Context, notify bool) (bool,string,bool) {
	if s==nil || ctx==nil { return false,"战绩刷新服务不可用",false }
	initialSession:=s.lcu.Snapshot()
	if !initialSession.Available {
		message:="英雄联盟客户端或 LCU 暂不可用，现有战绩缓存保持不变"
		s.setMessage(message)
		return false,message,false
	}
	s.mu.Lock()
	if s.busy { message:=s.message; s.mu.Unlock(); return false,message,false }
	s.busy=true
	s.message="正在刷新战绩…"
	s.mu.Unlock()
	defer func(){s.mu.Lock();s.busy=false;s.mu.Unlock()}()

	refreshCtx,cancel:=context.WithTimeout(ctx,45*time.Second)
	defer cancel()
	sessionGeneration:=initialSession.SessionGeneration
	first,err:=s.lcu.Get(refreshCtx,"/lol-summoner/v1/current-summoner")
	if err!=nil { return s.refreshFailed(fmt.Errorf("读取当前召唤师失败：%w",err)) }
	if current:=s.lcu.Snapshot();!current.Available||current.SessionGeneration!=sessionGeneration{return s.refreshFailed(errors.New("读取召唤师期间 LCU 会话发生变化，已丢弃本轮结果"))}
	puuid,account:=parseSummonerIdentity(first.Body)
	if puuid=="" { return s.refreshFailed(errors.New("当前账号没有 PUUID，无法读取战绩")) }
	config,err:=s.store.LoadConfig()
	if err!=nil { return s.refreshFailed(fmt.Errorf("读取战绩条配置失败：%w",err)) }
	endIndex:=config.MaxGames+20
	if endIndex<20 { endIndex=20 }
	if endIndex>100 { endIndex=100 }
	historyPath:=fmt.Sprintf("/lol-match-history/v1/products/lol/%s/matches?begIndex=0&endIndex=%d",puuid,endIndex-1)
	history,err:=s.lcu.Get(refreshCtx,historyPath)
	if err!=nil { return s.refreshFailed(fmt.Errorf("读取历史对局失败：%w",err)) }
	if current:=s.lcu.Snapshot();!current.Available||current.SessionGeneration!=sessionGeneration{return s.refreshFailed(errors.New("读取历史对局期间 LCU 会话发生变化，已丢弃本轮结果"))}
	second,err:=s.lcu.Get(refreshCtx,"/lol-summoner/v1/current-summoner")
	if err!=nil { return s.refreshFailed(fmt.Errorf("核验刷新期间账号失败：%w",err)) }
	secondPUUID,_:=parseSummonerIdentity(second.Body)
	latestSession:=s.lcu.Snapshot()
	if secondPUUID!=puuid || !latestSession.Available || latestSession.SessionGeneration!=sessionGeneration {
		return s.refreshFailed(errors.New("刷新期间账号或 LCU 会话发生变化，已丢弃本轮结果"))
	}
	cache,added,err:=s.store.MergeHistory(puuid,account,history.Body)
	if err!=nil { return s.refreshFailed(err) }
	message:=fmt.Sprintf("战绩刷新完成，账号 %s，缓存 %d 局，新增 %d 局",account,len(cache.Matches),added)
	s.setMessage(message)
	if added>0 && notify { select { case s.newMatches<-struct{}{}: default: } }
	s.logger.Info(fmt.Sprintf("[LOL 战绩条] %s",message))
	return true,message,added>0
}

func (s *MatchHistoryService) refreshFailed(err error) (bool,string,bool) {
	message:="战绩刷新失败："+err.Error()
	s.setMessage(message)
	s.logger.Info(fmt.Sprintf("[LOL 战绩条] %s",message))
	return false,message,false
}

func (s *MatchHistoryService) Snapshot() (BarSnapshot,error) {
	config,err:=s.store.LoadConfig()
	if err!=nil { return BarSnapshot{},err }
	s.mu.RLock()
	message,busy:=s.message,s.busy
	lobby:=cloneOptionalInt(s.lobbyMemberCount)
	s.mu.RUnlock()
	if !config.ShowLobbyMemberCount { lobby=nil }
	return s.store.Snapshot(config,lobby,message,busy)
}

func (s *MatchHistoryService) Config() (BarConfig,error) { return s.store.LoadConfig() }
func (s *MatchHistoryService) SaveConfig(config BarConfig) (BarConfig,error) { return s.store.SaveConfig(config) }

func (s *MatchHistoryService) NewBatch() (int64,error) {
	active,err:=s.store.ActiveAccount()
	if err!=nil { return 0,err }
	if active.PUUID=="" { return 0,errors.New("尚未识别当前游戏账号，无法开启新批次") }
	boundary:=time.Now().UnixMilli()
	if err:=s.store.SetManualBoundary(active.PUUID,boundary);err!=nil { return 0,err }
	s.setMessage("已开启新批次，等待下一局结算")
	return boundary,nil
}

func (s *MatchHistoryService) setMessage(message string) {
	s.mu.Lock(); s.message=message; s.mu.Unlock()
}

func (s *MatchHistoryService) LobbyMemberCount() *int {
	if s==nil { return nil }
	s.mu.RLock(); defer s.mu.RUnlock()
	return cloneOptionalInt(s.lobbyMemberCount)
}

func (s *MatchHistoryService) SubscribeLobby(buffer int) (<-chan *int,func()) {
	if s==nil { closed:=make(chan *int);close(closed);return closed,func(){} }
	if buffer<1 { buffer=1 }
	channel:=make(chan *int,buffer)
	s.mu.Lock();s.lobbySubscribers[channel]=struct{}{};s.mu.Unlock()
	var once sync.Once
	cancel:=func(){once.Do(func(){s.mu.Lock();if _,ok:=s.lobbySubscribers[channel];ok{delete(s.lobbySubscribers,channel);close(channel)};s.mu.Unlock()})}
	return channel,cancel
}

func (s *MatchHistoryService) autoRefreshWorker(ctx context.Context, done chan struct{}) {
	defer close(done)
	events, cancel := s.lcu.SubscribeGameflow(4)
	defer cancel()
	tracker := &matchGameflowTracker{}
	initialSnapshot := s.lcu.Snapshot()
	tracker.Observe(initialSnapshot.Available, initialSnapshot.SessionGeneration, initialSnapshot.Account, s.lcu.GameflowPhase())
	var chaseDeadline time.Time
	for {
		_, _, hasNew := s.refresh(ctx, false)
		if hasNew && !chaseDeadline.IsZero() {
			chaseDeadline = time.Time{}
			s.logger.Info(fmt.Sprintf("[LOL 战绩条] 已发现新对局，结束结算追赶窗口"))
		}
		interval := barIdleRefreshInterval
		if !chaseDeadline.IsZero() {
			if time.Now().After(chaseDeadline) {
				chaseDeadline = time.Time{}
				s.logger.Info(fmt.Sprintf("[LOL 战绩条] 5 分钟结算追赶窗口到期，恢复空闲刷新"))
			} else {
				interval = barChaseRefreshInterval
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select { case <-timer.C: default: }
			}
			return
		case event, ok := <-events:
			if !timer.Stop() {
				select { case <-timer.C: default: }
			}
			if !ok {
				events = nil
				continue
			}
			snapshot := s.lcu.Snapshot()
			if tracker.ObserveEvent(snapshot.Available, snapshot.SessionGeneration, snapshot.Account, event.Phase, s.lcu.GameflowPhase()) {
				chaseDeadline = time.Now().Add(barChaseWindow)
				s.logger.Info(fmt.Sprintf("[LOL 战绩条] 检测到离开对局：立即刷新并开启 5 分钟追赶窗口"))
			}
			// Return to the top immediately so the post-game refresh is not delayed.
		case <-s.newMatches:
			if !chaseDeadline.IsZero() {
				chaseDeadline = time.Time{}
				s.logger.Info(fmt.Sprintf("[LOL 战绩条] 手动刷新发现新对局，结束结算追赶窗口"))
			}
			if !timer.Stop() {
				select { case <-timer.C: default: }
			}
		case <-timer.C:
			snapshot := s.lcu.Snapshot()
			if tracker.Observe(snapshot.Available, snapshot.SessionGeneration, snapshot.Account, s.lcu.GameflowPhase()) {
				chaseDeadline = time.Now().Add(barChaseWindow)
				s.logger.Info(fmt.Sprintf("[LOL 战绩条] 检测到离开对局：立即刷新并开启 5 分钟追赶窗口"))
			}
		}
	}
}

func (s *MatchHistoryService) watchLobby(ctx context.Context,done chan struct{}) {
	defer close(done)
	ticker:=time.NewTicker(barLobbyRefreshInterval);defer ticker.Stop()
	events,cancel:=s.lcu.SubscribeGameflow(2);defer cancel()
	for {
		s.refreshLobbyCount()
		select {
		case <-ctx.Done(): return
		case _,ok:=<-events: if !ok { events=nil }
		case <-ticker.C:
		}
	}
}

func (s *MatchHistoryService) refreshLobbyCount() {
	snapshot:=s.lcu.Snapshot()
	if !snapshot.Available {
		s.setLobbyCount(nil)
		return
	}
	s.setLobbyCount(snapshot.LobbyMemberCount)
}

func (s *MatchHistoryService) setLobbyCount(count *int) {
	s.mu.Lock()
	if equalOptionalInt(s.lobbyMemberCount,count) { s.mu.Unlock();return }
	s.lobbyMemberCount=cloneOptionalInt(count)
	for subscriber:=range s.lobbySubscribers {
		select { case subscriber<-cloneOptionalInt(count): default:
			select { case<-subscriber:default: }
			select { case subscriber<-cloneOptionalInt(count):default: }
		}
	}
	s.mu.Unlock()
}

func parseSummonerIdentity(raw []byte) (string,string) {
	var payload map[string]any
	if json.Unmarshal(raw,&payload)!=nil { return "","" }
	puuid,_:=payload["puuid"].(string)
	name,_:=payload["gameName"].(string)
	if name=="" { name,_=payload["displayName"].(string) }
	tag,_:=payload["tagLine"].(string)
	account:=name
	if tag!="" { account+="#"+tag }
	return strings.TrimSpace(puuid),strings.TrimSpace(account)
}

func isGamingPhase(phase string) bool {
	switch phase {
	case "GameStart","InProgress","WaitingForStats","PreEndOfGame","EndOfGame","Reconnect":
		return true
	default:
		return false
	}
}

func cloneOptionalInt(value *int) *int { if value==nil{return nil};copy:=*value;return &copy }
func equalOptionalInt(left,right *int) bool { if left==nil||right==nil{return left==nil&&right==nil};return *left==*right }
