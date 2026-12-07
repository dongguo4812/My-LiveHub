package tft

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "net/url"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "sync"
 "time"

 "github.com/dongguo4812/My-LiveHub/app/internal/config"
 "github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
)

const (
 TFTRankStatusRanked = "ranked"
 TFTRankStatusProvisional = "provisional"
 TFTRankStatusUnranked = "unranked"
 TFTRankStatusUnavailable = "unavailable"
 TFTRankStatusUnknown = "unknown"
 TFTRankStatusClientUnavailable = "client_unavailable"
)

type TFTMatchRecord struct {
 MatchID string `json:"match_id"`
 Placement int `json:"placement"`
 GameStartMS int64 `json:"game_start_ms"`
 DurationMS int64 `json:"duration_ms"`
 QueueID string `json:"queue_id"`
 GameVersion string `json:"game_version,omitempty"`
 SetName string `json:"set_name,omitempty"`
 Augments []string `json:"augments,omitempty"`
}
type TFTRankedQueue struct {
 QueueType string `json:"queue_type"`
 Tier string `json:"tier,omitempty"`
 IsProvisional bool `json:"is_provisional"`
 ProvisionalGamesRemaining int `json:"provisional_games_remaining"`
 Division string `json:"division,omitempty"`
 DivisionRawType string `json:"division_raw_type,omitempty"`
 DivisionRawValue string `json:"division_raw_value,omitempty"`
 LeaguePoints int `json:"league_points"`
 Wins int `json:"wins,omitempty"`
 Losses int `json:"losses,omitempty"`
 Sources []string `json:"sources,omitempty"`
 Fields []string `json:"fields,omitempty"`
}

type TFTHistorySnapshot struct {
 Mode string `json:"mode"`
 RankStatus string `json:"rank_status"`
 Source string `json:"source"`
 UpdatedAt time.Time `json:"updated_at"`
 Ranked TFTRankedQueue `json:"ranked"`
 Matches []TFTMatchRecord `json:"matches"`
 Warning string `json:"warning,omitempty"`
 Batch TFTBatchSummary `json:"batch"`
}
type tftStoredHistory struct {
 Version int `json:"version"`
 Mode string `json:"mode"`
 RankStatus string `json:"rank_status"`
 Source string `json:"source"`
 UpdatedAt time.Time `json:"updated_at"`
 Ranked TFTRankedQueue `json:"ranked"`
 Matches []TFTMatchRecord `json:"matches"`
}
type TFTHistoryService struct { lcu *lcu.Service; dataRoot string; refreshMu sync.Mutex }
func NewTFTHistoryService(service *lcu.Service, dataRoot string) *TFTHistoryService { return &TFTHistoryService{lcu:service,dataRoot:dataRoot} }
func validTFTMode(mode string) bool { return mode==config.TFTRankedModeSolo || mode==config.TFTModeNormal || mode==config.TFTRankedModeDoubleUp }
func (s *TFTHistoryService) storagePath(puuid,mode string) string { hash:=sha256.Sum256([]byte(puuid)); return filepath.Join(s.dataRoot,hex.EncodeToString(hash[:]),mode+".json") }

func (s *TFTHistoryService) Snapshot(puuid,mode string) (TFTHistorySnapshot,error) {
 if s==nil || s.dataRoot=="" { return TFTHistorySnapshot{},errors.New("TFT 历史存储不可用") }; if strings.TrimSpace(puuid)=="" { return TFTHistorySnapshot{},errors.New("PUUID 不可用") }
 if !validTFTMode(mode) { return TFTHistorySnapshot{},errors.New("无效的 TFT 排位模式") }
 raw,err:=os.ReadFile(s.storagePath(puuid,mode))
 if errors.Is(err,os.ErrNotExist) { return TFTHistorySnapshot{Mode:mode,RankStatus:TFTRankStatusUnknown,Matches:[]TFTMatchRecord{}},nil }
 if err!=nil { return TFTHistorySnapshot{},err }
 var v tftStoredHistory
 if err=json.Unmarshal(raw,&v);err!=nil{return TFTHistorySnapshot{},fmt.Errorf("读取 TFT 历史失败: %w",err)}
 rankStatus:=v.RankStatus; if rankStatus=="" { rankStatus=TFTRankStatusUnknown }
 originalCount:=len(v.Matches); v.Matches=limitTFTHistory(v.Matches)
 if len(v.Matches)!=originalCount { if err:=s.save(puuid,v);err!=nil{return TFTHistorySnapshot{},fmt.Errorf("清理超出上限的 TFT 历史失败: %w",err)} }
 return TFTHistorySnapshot{Mode:v.Mode,RankStatus:rankStatus,Source:v.Source,UpdatedAt:v.UpdatedAt,Ranked:v.Ranked,Matches:v.Matches},nil
}

func limitTFTHistory(matches []TFTMatchRecord) []TFTMatchRecord {
 ordered:=append([]TFTMatchRecord(nil),matches...)
 sort.SliceStable(ordered,func(i,j int)bool{return ordered[i].GameStartMS>ordered[j].GameStartMS})
 result:=make([]TFTMatchRecord,0,minIntTFT(100,len(ordered)))
 seen:=make(map[string]struct{},len(ordered))
 for _,match:=range ordered {
  if match.MatchID!="" { if _,exists:=seen[match.MatchID];exists { continue }; seen[match.MatchID]=struct{}{} }
  result=append(result,match)
  if len(result)==100 { break }
 }
 return result
}

func (s *TFTHistoryService) save(puuid string,v tftStoredHistory) error {
 v.Matches=limitTFTHistory(v.Matches)
 path:=s.storagePath(puuid,v.Mode);if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return err}
 raw,err:=json.MarshalIndent(v,"","  ");if err!=nil{return err}
 tmp:=path+".tmp";if err=os.WriteFile(tmp,raw,0600);err!=nil{return err}
 if err=os.Rename(tmp,path);err!=nil{_ = os.Remove(tmp);return err};return nil
}

func (s *TFTHistoryService) Refresh(ctx context.Context,mode string)(TFTHistorySnapshot,error) {
 if s==nil||s.lcu==nil{return TFTHistorySnapshot{},errors.New("共享 LCU 服务不可用")}
 if ctx==nil||!validTFTMode(mode){return TFTHistorySnapshot{},errors.New("TFT 刷新参数无效")}; s.refreshMu.Lock(); defer s.refreshMu.Unlock()
 accountResult,err:=s.lcu.Get(ctx,"/lol-summoner/v1/current-summoner");if err!=nil{return TFTHistorySnapshot{},err}
 account,err:=decodeTFTJSON(accountResult.Body);if err!=nil{return TFTHistorySnapshot{},errors.New("当前账号响应格式无效")}
 puuid:=tftString(account,"puuid");if puuid==""{return TFTHistorySnapshot{},errors.New("当前账号缺少 PUUID")}
 ranked:=TFTRankedQueue{}
 rankStatus:=TFTRankStatusUnavailable
 if rr,e:=s.lcu.Get(ctx,"/lol-ranked/v1/current-ranked-stats");e==nil{
  rankStatus=TFTRankStatusUnknown
  if value,de:=decodeTFTJSON(rr.Body);de==nil{
   wanted:="RANKED_TFT";if mode==config.TFTRankedModeDoubleUp{wanted="RANKED_TFT_DOUBLE_UP"}
   rankStatus=TFTRankStatusUnknown
   for _,q:=range parseTFTRankedQueues(value){if q.QueueType==wanted{ranked=q;rankStatus=classifyTFTRankStatus(q);break}}
  }
 }
 matches,err:=s.fetchLCU(ctx,puuid)
 if err!=nil {
  if previous,re:=s.Snapshot(puuid,mode);re==nil&&len(previous.Matches)>0 {
   previous.Warning="LCU 历史刷新失败，保留上次成功数据"
   return previous,fmt.Errorf("%s: %w",previous.Warning,err)
  }
  return TFTHistorySnapshot{},fmt.Errorf("获取 LCU TFT 历史失败: %w",err)
 }
 source:="lcu"
 warning:=""
 if rankStatus==TFTRankStatusUnavailable { warning="段位接口获取失败" } else if rankStatus==TFTRankStatusUnknown { warning="段位字段缺失或队列未返回；不能据此判定为未定级" }
 matches,err=s.filterQueue(ctx,matches,mode);if err!=nil{return TFTHistorySnapshot{},err}
 matches=limitTFTHistory(matches)
 now:=time.Now();stored:=tftStoredHistory{Version:1,Mode:mode,RankStatus:rankStatus,Source:source,UpdatedAt:now,Ranked:ranked,Matches:matches}
 if err=s.save(puuid,stored);err!=nil{return TFTHistorySnapshot{},fmt.Errorf("保存 TFT 历史失败: %w",err)}
 return TFTHistorySnapshot{Mode:mode,RankStatus:rankStatus,Source:source,UpdatedAt:now,Ranked:ranked,Matches:matches,Warning:warning},nil
}


func (s *TFTHistoryService) fetchLCU(ctx context.Context,puuid string)([]TFTMatchRecord,error) {
 result,err:=s.lcu.Get(ctx,"/lol-match-history/v1/products/tft/"+url.PathEscape(puuid)+"/matches");if err!=nil{return nil,err}
 value,err:=decodeTFTJSON(result.Body);if err!=nil{return nil,errors.New("LCU TFT 历史 JSON 无效")}
 return parseTFTMatchRecords(value,puuid),nil
}


func classifyTFTRankStatus(queue TFTRankedQueue) string {
 tier := strings.ToUpper(strings.TrimSpace(queue.Tier))
 // A populated tier always takes precedence over provisional metadata.
 if tier != "" {
  switch tier {
  case "NONE", "UNRANKED":
   return TFTRankStatusUnranked
  case "IRON", "BRONZE", "SILVER", "GOLD", "PLATINUM", "EMERALD", "DIAMOND", "MASTER", "GRANDMASTER", "CHALLENGER":
   return TFTRankStatusRanked
  default:
   return TFTRankStatusUnknown
  }
 }
 if queue.IsProvisional {
  return TFTRankStatusProvisional
 }
 return TFTRankStatusUnknown
}


func tftStringArray(object map[string]any, keys ...string) []string {
	for _, key := range keys {
		raw, exists := object[key]
		if !exists { continue }
		values, ok := raw.([]any)
		if !ok { continue }
		out := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, strings.TrimSpace(text))
			}
		}
		return out
	}
	return nil
}

func parseTFTMatchRecords(value any,puuid string)[]TFTMatchRecord {
 games:=findTFTGames(value);out:=make([]TFTMatchRecord,0,len(games));seen:=map[string]bool{}
 for _,raw:=range games {
  game:=raw;if wrapper,ok:=raw.(map[string]any);ok{if inner,exists:=wrapper["json"];exists{game=inner}}
  object,ok:=game.(map[string]any);if !ok{continue}
  id:=firstTFTString(object,"gameId","game_id","matchId","match_id");if id==""||seen[id]{continue};seen[id]=true
  rawParticipants:=object["participants"];if rawParticipants==nil{rawParticipants=object["participant"]}
  participants,_:=rawParticipants.([]any);if p,ok:=rawParticipants.(map[string]any);ok{participants=[]any{p}}
  placement:=0;augments:=[]string{};for _,rawP:=range participants{p,ok:=rawP.(map[string]any);if ok&&tftString(p,"puuid")==puuid{placement=tftInt(p,"placement");augments=tftStringArray(p,"augments","augmentIds","augment_ids");break}}
  if placement<1||placement>8{continue}
  out=append(out,TFTMatchRecord{MatchID:id,Placement:placement,GameStartMS:firstTFTTimestamp(object,"game_datetime","gameCreation","game_creation","game_start_ms"),DurationMS:firstTFTDuration(object,"game_length","gameLength","game_length_ms"),QueueID:firstTFTString(object,"queueId","queue_id"),GameVersion:firstTFTString(object,"game_version","gameVersion"),SetName:firstTFTString(object,"tft_set_core_name","setCoreName","tftSetCoreName"),Augments:augments})
 }
 sort.Slice(out,func(i,j int)bool{return out[i].GameStartMS>out[j].GameStartMS});return out
}
func (s *TFTHistoryService) filterQueue(ctx context.Context, matches []TFTMatchRecord, mode string) ([]TFTMatchRecord, error) {
	return filterTFTMatchesByQueueMode(ctx, matches, mode, func(ctx context.Context, queueID string) (TFTQueueMetadata, error) {
		result, err := s.lcu.Get(ctx, "/lol-game-queues/v1/queues/"+url.PathEscape(queueID))
		if err != nil { return TFTQueueMetadata{}, err }
		value, err := decodeTFTJSON(result.Body)
		if err != nil { return TFTQueueMetadata{}, err }
		object, ok := value.(map[string]any)
		if !ok { return TFTQueueMetadata{}, errors.New("TFT 队列元数据结构无效") }
		return TFTQueueMetadata{
			QueueID: queueID, QueueType: firstTFTString(object, "queueType", "queue_type"), Status: "available",
			GameMode: firstTFTString(object, "gameMode", "game_mode"),
			Name: firstTFTString(object, "name", "queueName"),
			Description: firstTFTString(object, "description"),
			QueueAvailability: firstTFTString(object, "queueAvailability", "queue_availability"),
		}, nil
	})
}

// A single unresolvable/unknown queue is excluded without discarding other
// confirmed matches. Only cancellation aborts the whole filtering operation.
func filterTFTMatchesByQueueMode(ctx context.Context, matches []TFTMatchRecord, mode string, resolve func(context.Context, string) (TFTQueueMetadata, error)) ([]TFTMatchRecord, error) {
	cache := make(map[string]string)
	out := make([]TFTMatchRecord, 0, len(matches))
	for _, match := range matches {
		if err := ctx.Err(); err != nil { return nil, err }
		if match.QueueID == "" { continue }
		classification, ok := cache[match.QueueID]
		if !ok {
			classification = classifyTFTQueueID(match.QueueID)
			if classification == TFTQueueModeUnknown {
				metadata, err := resolve(ctx, match.QueueID)
				if ctx.Err() != nil { return nil, ctx.Err() }
				if err != nil { cache[match.QueueID] = TFTQueueModeUnknown; continue }
				classification = classifyTFTQueueMetadata(metadata)
			}
			cache[match.QueueID] = classification
		}
		if classification == mode { out = append(out, match) }
	}
	return out, nil
}
