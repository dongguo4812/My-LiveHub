package lcu

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Credentials struct { Port int; Token string; Source string }
type HTTPResult struct { Status int; Body []byte; ContentType string }
type GameflowEvent struct { Previous string; Phase string; At time.Time }
type Snapshot struct {
	SessionGeneration uint64 `json:"session_generation,omitempty"`
	Available bool `json:"available"`
	Source string `json:"source,omitempty"`
	Account string `json:"account,omitempty"`
	LobbyMemberCount *int `json:"lobby_member_count,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
	Message string `json:"message"`
}
type Service struct {
	mu sync.RWMutex
	startMu sync.Mutex
	client *http.Client
	credentials Credentials
	riotClientCredentials RiotClientCredentials
	snapshot Snapshot
	ctx context.Context
	cancel context.CancelFunc
	done chan struct{}
	scanDone chan struct{}
	server *http.Server
	listener net.Listener
	gameflowDone chan struct{}
	gameflowPhase string
	sessionGeneration uint64
	gameflowSubscribers map[chan GameflowEvent]struct{}
	clientPath string
	bridgeToken string
	bridgeURL string
}
// NewService accepts the client installation path from the application host;
// the shared LCU package does not read or depend on a Hex-specific config file.
func NewService(clientPath string) *Service {
	return &Service{clientPath:strings.TrimSpace(clientPath),snapshot:Snapshot{Message:"正在识别英雄联盟客户端"},gameflowSubscribers:make(map[chan GameflowEvent]struct{})}
}
func (s *Service) Start(parent context.Context) error {
	if s==nil{return errors.New("LCU 共享服务不可用")};if parent==nil{return errors.New("LCU 启动上下文不可用")}
	s.startMu.Lock();defer s.startMu.Unlock();s.mu.RLock();running:=s.cancel!=nil;s.mu.RUnlock();if running{return nil};if err:=parent.Err();err!=nil{return err}
	secret:=make([]byte,32);if _,err:=rand.Read(secret);err!=nil{return fmt.Errorf("生成 LCU IPC 令牌失败: %w",err)}
	listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{return fmt.Errorf("启动 LCU 本地 IPC 失败: %w",err)}
	ctx,cancel:=context.WithCancel(context.WithoutCancel(parent))
	client:=&http.Client{Transport:&http.Transport{Proxy:nil,TLSClientConfig:&tls.Config{InsecureSkipVerify:true,MinVersion:tls.VersionTLS12}},Timeout:8*time.Second} // #nosec G402 -- LCU is restricted to loopback.
	srv:=&http.Server{Handler:http.HandlerFunc(s.handleBridge),ReadHeaderTimeout:3*time.Second}
	s.mu.Lock();s.client,s.ctx,s.cancel,s.done=client,ctx,cancel,make(chan struct{});s.listener,s.server=listener,srv;s.gameflowDone=make(chan struct{});s.gameflowPhase="";s.bridgeToken=hex.EncodeToString(secret);s.bridgeURL="http://"+listener.Addr().String();s.credentials=Credentials{};s.riotClientCredentials=RiotClientCredentials{};s.snapshot=Snapshot{SessionGeneration:s.sessionGeneration,Message:"正在识别英雄联盟客户端"};done:=s.done;scanDone:=make(chan struct{});s.scanDone=scanDone;s.mu.Unlock()
	go func(){defer close(done);_ = srv.Serve(listener)}()
	go func(){defer close(scanDone);s.discoveryLoop(ctx)}()
	go s.gameflowLoop(ctx,s.gameflowDone)
	return nil
}
func(s *Service)Stop(ctx context.Context)error{
	if s==nil{return nil};if ctx==nil{return errors.New("LCU shutdown context is required")}
	s.startMu.Lock();defer s.startMu.Unlock();s.mu.Lock();cancel,srv,done,scanDone,gameflowDone,client:=s.cancel,s.server,s.done,s.scanDone,s.gameflowDone,s.client;if cancel==nil{s.mu.Unlock();return nil};cancel();s.mu.Unlock()
	var stopErr error;if srv!=nil{if err:=srv.Shutdown(ctx);err!=nil{stopErr=errors.Join(stopErr,err);_ = srv.Close()}}
	select{case<-done:case<-ctx.Done():stopErr=errors.Join(stopErr,ctx.Err())}
	select{case<-scanDone:case<-ctx.Done():stopErr=errors.Join(stopErr,ctx.Err())}
	select{case<-gameflowDone:case<-ctx.Done():stopErr=errors.Join(stopErr,ctx.Err())}
	s.mu.Lock();if stopErr==nil{if s.credentials.Port>0{s.sessionGeneration++};s.client,s.credentials,s.riotClientCredentials,s.ctx,s.cancel,s.done,s.scanDone,s.gameflowDone=nil,Credentials{},RiotClientCredentials{},nil,nil,nil,nil,nil;s.server,s.listener,s.bridgeToken,s.bridgeURL=nil,nil,"","";s.gameflowPhase="";for subscriber:=range s.gameflowSubscribers{delete(s.gameflowSubscribers,subscriber);close(subscriber)};s.snapshot=Snapshot{SessionGeneration:s.sessionGeneration,Message:"LCU 共享服务已停止"}};s.mu.Unlock()
	if client!=nil&&stopErr==nil{client.CloseIdleConnections()};return stopErr
}
func(s *Service)discoveryLoop(ctx context.Context){ticker:=time.NewTicker(5*time.Second);defer ticker.Stop();s.scanOnce();for{select{case<-ctx.Done():return;case<-ticker.C:s.scanOnce()}}}
func (s *Service) scanOnce() {
	s.mu.RLock()
	client, previous, ctx, clientPath := s.client, s.credentials, s.ctx, s.clientPath
	s.mu.RUnlock()
	if client == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	s.refreshRiotClientCredentials(client, clientPath)
	if previous.Port > 0 && validateCredentials(client, previous) {
		s.mu.Lock()
		if s.client == client {
			s.snapshot.Available = true
			s.snapshot.SessionGeneration = s.sessionGeneration
			s.snapshot.Source = previous.Source
			s.snapshot.CheckedAt = time.Now()
			s.snapshot.Message = "客户端已识别，LCU 连接可用"
		}
		s.mu.Unlock()
		return
	}

	credentials, source, found, discoveryErr := discoverCredentials(client, clientPath)
	if discoveryErr != nil {
		s.mu.Lock()
		if s.client == client && ctx.Err() == nil {
			if s.credentials.Port > 0 { s.sessionGeneration++ }
			s.credentials = Credentials{}
			message := discoveryErr.Error()
			if !found {
				message = "未检测到可用的英雄联盟客户端"
			}
			s.snapshot = Snapshot{SessionGeneration:s.sessionGeneration, Message: message, CheckedAt: time.Now()}
		}
		s.mu.Unlock()
		return
	}

	credentials.Source = source
	account := ""
	if data, requestErr := lcuGetJSON(client,
		fmt.Sprintf("https://127.0.0.1:%d/lol-summoner/v1/current-summoner", credentials.Port),
		"riot", credentials.Token, 3*time.Second); requestErr == nil {
		var value map[string]any
		if json.Unmarshal(data.Body, &value) == nil {
			account, _ = value["gameName"].(string)
			if account == "" {
				account, _ = value["displayName"].(string)
			}
			if tag, _ := value["tagLine"].(string); tag != "" {
				account += "#" + tag
			}
		}
	}
	s.mu.Lock()
	if s.client == client && ctx.Err() == nil {
		credentialsChanged := s.credentials.Port != credentials.Port || s.credentials.Token != credentials.Token
		accountChanged := s.snapshot.Account != account
		if credentialsChanged || accountChanged {
			s.sessionGeneration++
		}
		if credentialsChanged || accountChanged {
			// Do not let a queued phase from the previous account be mistaken
			// for a transition in the new LCU session.
			s.gameflowPhase = ""
		}
		s.credentials = credentials
		s.snapshot = Snapshot{
			SessionGeneration: s.sessionGeneration, Available: true, Source: source, Account: account,
			CheckedAt: time.Now(), Message: "客户端已识别，LCU 连接可用",
		}
	}
	s.mu.Unlock()
}

func (s *Service) refreshRiotClientCredentials(client *http.Client, clientPath string) {
	s.mu.RLock()
	previous := s.riotClientCredentials
	s.mu.RUnlock()
	if previous.Port > 0 && validateRiotClientCredentials(client, previous) { return }
	credentials, source, found := discoverRiotClientCredentials(client, clientPath)
	if !found { return }
	credentials.Source = source
	s.mu.Lock()
	if s.client == client { s.riotClientCredentials = credentials }
	s.mu.Unlock()
}

func (s *Service) SubscribeGameflow(buffer int) (<-chan GameflowEvent, func()) {
	if s == nil { closed := make(chan GameflowEvent); close(closed); return closed, func() {} }
	if buffer < 1 { buffer = 1 }
	channel := make(chan GameflowEvent, buffer)
	s.mu.Lock()
	s.gameflowSubscribers[channel] = struct{}{}
	s.mu.Unlock()
	var once sync.Once
	cancel := func() { once.Do(func() { s.mu.Lock(); if _, ok := s.gameflowSubscribers[channel]; ok { delete(s.gameflowSubscribers, channel); close(channel) }; s.mu.Unlock() }) }
	return channel, cancel
}

func (s *Service) GameflowPhase() string {
	if s == nil { return "" }
	s.mu.RLock(); defer s.mu.RUnlock()
	return s.gameflowPhase
}

func (s *Service) gameflowLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		if s.Snapshot().Available {
			result, err := s.Get(ctx, "/lol-gameflow/v1/gameflow-phase")
			if err == nil {
				var phase string
				if json.Unmarshal(result.Body, &phase) == nil {
					if isLobbyMemberCountPhase(phase) {
						lobby, lobbyErr := s.Get(ctx, "/lol-lobby/v2/lobby")
						if lobbyErr == nil {
							if count, valid := parseLobbyMemberCount(lobby.Body); valid {
								s.publishLobbyMemberCount(count)
							}
						}
					} else {
						s.publishLobbyMemberCount(nil)
					}
					s.publishGameflowPhase(phase)
				}
			}
		}
		timer := time.NewTimer(10 * time.Second)
		select {
		case <-ctx.Done():
			if !timer.Stop() { select { case <-timer.C: default: } }
			return
		case <-timer.C:
		}
	}
}

func (s *Service) publishLobbyMemberCount(count *int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if equalLobbyCount(s.snapshot.LobbyMemberCount,count) { return }
	if count==nil { s.snapshot.LobbyMemberCount=nil } else { value:=*count; s.snapshot.LobbyMemberCount=&value }
}

func equalLobbyCount(left,right *int) bool {
	if left==nil||right==nil { return left==nil&&right==nil }
	return *left==*right
}

func parseLobbyMemberCount(body []byte) (*int,bool) {
	var payload struct { Members []json.RawMessage `json:"members"` }
	if err:=json.Unmarshal(body,&payload);err!=nil { return nil,false }
	if len(payload.Members)==0 { return nil,true }
	count:=len(payload.Members)
	return &count,true
}

func isLobbyMemberCountPhase(phase string) bool {
	switch phase {
	case "Lobby","Matchmaking","ReadyCheck","ChampSelect":
		return true
	default:
		return false
	}
}

func (s *Service) publishGameflowPhase(phase string) {
	s.mu.Lock(); defer s.mu.Unlock()
	if phase == s.gameflowPhase { return }
	event := GameflowEvent{Previous:s.gameflowPhase, Phase:phase, At:time.Now()}
	s.gameflowPhase = phase
	for subscriber := range s.gameflowSubscribers {
		select { case subscriber <- event: default:
			select { case <-subscriber: default: }
			select { case subscriber <- event: default: }
		}
	}
}

func(s *Service)Snapshot()Snapshot{if s==nil{return Snapshot{Message:"LCU 共享服务不可用"}};s.mu.RLock();defer s.mu.RUnlock();snapshot:=s.snapshot;if snapshot.LobbyMemberCount!=nil{count:=*snapshot.LobbyMemberCount;snapshot.LobbyMemberCount=&count};return snapshot}
func(s *Service)BridgeConfig()(string,string,error){if s==nil{return "","",errors.New("LCU 共享服务不可用")};s.mu.RLock();defer s.mu.RUnlock();if s.cancel==nil||s.bridgeURL==""||s.bridgeToken==""{return "","",errors.New("LCU 共享服务尚未启动")};return s.bridgeURL,s.bridgeToken,nil}
func(s *Service)Get(ctx context.Context,path string)(HTTPResult,error){
	if s==nil||ctx==nil{return HTTPResult{},errors.New("LCU 请求上下文不可用")};if !validAPIPath(path){return HTTPResult{},errors.New("LCU API 路径不在允许范围内")}
	s.mu.RLock();client,credentials:=s.client,s.credentials;s.mu.RUnlock();if client==nil||credentials.Port==0||credentials.Token==""{return HTTPResult{},errors.New("尚未识别到可用的 LCU 会话")};if strings.HasPrefix(path, "/riotclient/") { return HTTPResult{}, errors.New("Riot Client API 必须使用独立的 Riot Client 会话") }
	requestCtx,cancel:=context.WithTimeout(ctx,8*time.Second);defer cancel()
	return lcuGetJSONContext(requestCtx,client,fmt.Sprintf("https://127.0.0.1:%d%s",credentials.Port,path),"riot",credentials.Token)
}
func (s *Service) GetRiotClient(ctx context.Context, path string) (HTTPResult, error) {
	if s == nil || ctx == nil { return HTTPResult{}, errors.New("Riot Client 请求上下文不可用") }
	if path != "/riotclient/region-locale" { return HTTPResult{}, errors.New("Riot Client API 路径不在允许范围内") }
	s.mu.RLock(); client, credentials := s.client, s.riotClientCredentials; s.mu.RUnlock()
	if client == nil || credentials.Port == 0 || credentials.Token == "" { return HTTPResult{}, errors.New("尚未识别到可用的 Riot Client 会话") }
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second); defer cancel()
	return lcuGetJSONContext(requestCtx, client, fmt.Sprintf("https://127.0.0.1:%d%s", credentials.Port, path), "riot", credentials.Token)
}

func validAPIPath(path string)bool{if path==""||!strings.HasPrefix(path,"/")||strings.HasPrefix(path,"//")||strings.Contains(path,"\\"){return false};u,err:=url.ParseRequestURI(path);if err!=nil||u.IsAbs()||u.Host!=""{return false};p:=u.EscapedPath();if strings.Contains(p,"..")||strings.Contains(strings.ToLower(p),"%2e"){return false};for _,prefix:=range []string{"/lol-","/entitlements/","/client-config/","/riotclient/"}{if strings.HasPrefix(u.Path,prefix){return true}};return false}
func bridgePathAllowed(raw string) bool {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || !validAPIPath(raw) {
		return false
	}
	path := parsed.Path
	switch path {
	case "/lol-patch/v1/game-version", "/lol-summoner/v1/current-summoner",
		"/lol-lobby/v2/lobby", "/lol-gameflow/v1/gameflow-phase":
		return parsed.RawQuery == ""
	}
	const historyPrefix = "/lol-match-history/v1/products/lol/"
	if strings.HasPrefix(path, historyPrefix) && strings.HasSuffix(path, "/matches") {
		puuid := strings.TrimSuffix(strings.TrimPrefix(path, historyPrefix), "/matches")
		if puuid == "" || strings.Contains(puuid, "/") {
			return false
		}
		for _, char := range puuid {
			if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') &&
				!(char >= '0' && char <= '9') && char != '-' && char != '_' {
				return false
			}
		}
		for key, values := range parsed.Query() {
			if (key != "begIndex" && key != "endIndex") || len(values) != 1 || values[0] == "" {
				return false
			}
			for _, char := range values[0] {
				if char < '0' || char > '9' {
					return false
				}
			}
		}
		return true
	}
	const iconPrefix = "/lol-game-data/assets/v1/champion-icons/"
	if strings.HasPrefix(path, iconPrefix) && strings.HasSuffix(path, ".png") && parsed.RawQuery == "" {
		id := strings.TrimSuffix(strings.TrimPrefix(path, iconPrefix), ".png")
		if id == "" { return false }
		for _, char := range id { if char < '0' || char > '9' { return false } }
		return true
	}
	return false
}

func(s *Service)handleBridge(w http.ResponseWriter,r *http.Request){
	if r.Method!=http.MethodGet{http.Error(w,"method not allowed",http.StatusMethodNotAllowed);return}
	s.mu.RLock();token:=s.bridgeToken;snapshot:=s.snapshot;s.mu.RUnlock();if token==""||r.Header.Get("Authorization")!="Bearer "+token{http.Error(w,"unauthorized",http.StatusUnauthorized);return}
	if r.URL.Path=="/status"{w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(snapshot);return}
	if r.URL.Path!="/request"{http.NotFound(w,r);return}
	path:=r.URL.Query().Get("path");if !bridgePathAllowed(path){http.Error(w,"forbidden",http.StatusForbidden);return}
	result,err:=s.Get(r.Context(),path);if err!=nil{http.Error(w,err.Error(),http.StatusServiceUnavailable);return}
	contentType:=result.ContentType;if contentType==""{contentType="application/json"};w.Header().Set("Content-Type",contentType);w.WriteHeader(result.Status);_,_=w.Write(result.Body)
}
func lcuGetJSON(client *http.Client,target,username,password string,timeout time.Duration)(HTTPResult,error){ctx,cancel:=context.WithTimeout(context.Background(),timeout);defer cancel();return lcuGetJSONContext(ctx,client,target,username,password)}
func lcuGetJSONContext(ctx context.Context,client *http.Client,target,username,password string)(HTTPResult,error){
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,target,nil);if err!=nil{return HTTPResult{},errors.New("LCU 请求地址无效")};req.Header.Set("Accept","application/json,image/png");req.SetBasicAuth(username,password)
	resp,err:=client.Do(req);if err!=nil{return HTTPResult{},fmt.Errorf("LCU TCP/TLS 连接失败: %w",err)};defer resp.Body.Close()
	body,err:=io.ReadAll(io.LimitReader(resp.Body,16<<20));if err!=nil{return HTTPResult{Status:resp.StatusCode},errors.New("读取 LCU 响应失败")}
	if resp.StatusCode<200||resp.StatusCode>=300{return HTTPResult{Status:resp.StatusCode,Body:body,ContentType:resp.Header.Get("Content-Type")},fmt.Errorf("LCU 返回 HTTP %d",resp.StatusCode)}
	return HTTPResult{Status:resp.StatusCode,Body:body,ContentType:resp.Header.Get("Content-Type")},nil
}

func decodeJSON(raw []byte) (any, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func stringField(value any, key string) string {
	object, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	text, _ := object[key].(string)
	return text
}
