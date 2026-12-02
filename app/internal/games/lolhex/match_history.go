package lolhex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const matchCacheLimit = 100

type MatchRecord struct {
	GameID     string `json:"gameId"`
	StartMS    int64  `json:"startMs"`
	EndMS      int64  `json:"endMs"`
	DurationS  int64  `json:"durationS"`
	GameMode   string `json:"gameMode"`
	GameType   string `json:"gameType"`
	QueueID    int64  `json:"queueId"`
	ChampionID int64  `json:"championId"`
	Win        bool   `json:"win"`
	Remake     bool   `json:"remake"`
	Kills      int64  `json:"kills"`
	Deaths     int64  `json:"deaths"`
	Assists    int64  `json:"assists"`
}

type AccountMatchCache struct {
	PUUID             string        `json:"puuid"`
	Account           string        `json:"account"`
	Platform          string        `json:"platform"`
	Matches           []MatchRecord `json:"matches"`
	ManualBoundaryMS  int64         `json:"manual_boundary_ms"`
	FetchedAt         float64       `json:"fetched_at,omitempty"`
}

type ActiveMatchAccount struct {
	PUUID    string  `json:"puuid"`
	Account  string  `json:"account"`
	Platform string  `json:"platform"`
	UpdatedAt float64 `json:"updated_at"`
}

type BarConfig struct {
	MaxGames              int  `json:"max_games"`
	ModeFilter            int  `json:"mode_filter"`
	BatchGapMin           int  `json:"batch_gap_min"`
	ShowLobbyMemberCount  bool `json:"show_lobby_member_count"`
}

func DefaultBarConfig() BarConfig {
	return BarConfig{MaxGames: 5, ModeFilter: 1, BatchGapMin: 100000, ShowLobbyMemberCount: true}
}

func (c BarConfig) Normalized() BarConfig {
	if c.MaxGames < 1 { c.MaxGames = 1 }
	if c.MaxGames > 100 { c.MaxGames = 100 }
	if c.ModeFilter != 1 { c.ModeFilter = 2 }
	if c.BatchGapMin < 1 { c.BatchGapMin = 1 }
	if c.BatchGapMin > 100000 { c.BatchGapMin = 100000 }
	return c
}

type BarGame struct {
	Win        bool   `json:"win"`
	ChampionID int64  `json:"champion_id"`
	K          int64  `json:"k"`
	D          int64  `json:"d"`
	A          int64  `json:"a"`
	GameID     string `json:"gameId"`
}

type BarSnapshot struct {
	Games            []BarGame `json:"games"`
	Account          string    `json:"account"`
	Region           string    `json:"region"`
	LobbyMemberCount *int      `json:"lobby_member_count"`
	Wins             int       `json:"wins"`
	Losses           int       `json:"losses"`
	Config           BarConfig `json:"config"`
	Status           string    `json:"status"`
	Busy             bool      `json:"busy"`
	FetchedAt        float64   `json:"fetched_at"`
}

type MatchHistoryStore struct {
	mu          sync.Mutex
	dataDir     string
	accountsDir string
	activePath  string
	configPath  string
}

func NewMatchHistoryStore(dataDir string) (*MatchHistoryStore, error) {
	return NewMatchHistoryStoreWithConfigPath(dataDir, filepath.Join(dataDir, "bar_config.json"))
}

func NewMatchHistoryStoreWithConfigPath(dataDir, configPath string) (*MatchHistoryStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("LOL match history data directory is required")
	}
	if strings.TrimSpace(configPath) == "" {
		return nil, errors.New("LOL match history config path is required")
	}
	store := &MatchHistoryStore{
		dataDir: dataDir,
		accountsDir: filepath.Join(dataDir, "bar_accounts"),
		activePath: filepath.Join(dataDir, "bar_active_account.json"),
		configPath: configPath,
	}
	if err := os.MkdirAll(store.accountsDir, 0755); err != nil {
		return nil, fmt.Errorf("create per-account match cache directory: %w", err)
	}
	return store, nil
}

func (s *MatchHistoryStore) accountPath(puuid string) (string, error) {
	if s == nil || strings.TrimSpace(puuid) == "" {
		return "", errors.New("PUUID is required for account match cache")
	}
	var safe strings.Builder
	for _, r := range strings.TrimSpace(puuid) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			safe.WriteRune(r)
		}
	}
	if safe.Len() == 0 {
		return "", errors.New("PUUID contains no safe filename characters")
	}
	return filepath.Join(s.accountsDir, safe.String()+".json"), nil
}

func (s *MatchHistoryStore) LoadAccount(puuid string) (AccountMatchCache, error) {
	path, err := s.accountPath(puuid)
	if err != nil { return AccountMatchCache{}, err }
	s.mu.Lock()
	defer s.mu.Unlock()
	var cache AccountMatchCache
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return AccountMatchCache{}, fmt.Errorf("read account match cache: %w", err)
	}
	if err == nil {
		if err := json.Unmarshal(data, &cache); err != nil {
			return AccountMatchCache{}, fmt.Errorf("decode account match cache: %w", err)
		}
		if cache.PUUID != puuid {
			cache = AccountMatchCache{}
		}
	}
	if cache.PUUID == "" {
		cache = AccountMatchCache{PUUID: puuid, Matches: []MatchRecord{}}
	}
	if cache.Matches == nil { cache.Matches = []MatchRecord{} }
	return cache, nil
}

func (s *MatchHistoryStore) MergeHistory(puuid, account string, raw []byte) (AccountMatchCache, int, error) {
	if s == nil || strings.TrimSpace(puuid) == "" {
		return AccountMatchCache{}, 0, errors.New("PUUID is required to merge match history")
	}
	payload, err := decodeMatchJSON(raw)
	if err != nil { return AccountMatchCache{}, 0, err }
	platform := matchString(payload["platformId"])
	gamesObject := matchMap(payload["games"])
	games := matchSlice(gamesObject["games"])
	if games == nil { return AccountMatchCache{}, 0, errors.New("match history response does not contain games.games") }
	path, err := s.accountPath(puuid)
	if err != nil { return AccountMatchCache{}, 0, err }

	s.mu.Lock()
	defer s.mu.Unlock()
	cache := AccountMatchCache{PUUID: puuid, Account: account, Platform: platform, Matches: []MatchRecord{}}
	if data, readErr := os.ReadFile(path); readErr == nil {
		if decodeErr := json.Unmarshal(data, &cache); decodeErr != nil {
			return AccountMatchCache{}, 0, fmt.Errorf("decode account match cache: %w", decodeErr)
		}
		if cache.PUUID != puuid { cache = AccountMatchCache{PUUID: puuid, Matches: []MatchRecord{}} }
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return AccountMatchCache{}, 0, fmt.Errorf("read account match cache: %w", readErr)
	}
	if cache.Matches == nil { cache.Matches = []MatchRecord{} }

	indexed := make(map[string]MatchRecord, len(cache.Matches)+len(games))
	for _, record := range cache.Matches {
		if record.GameID != "" { indexed[record.GameID] = record }
	}
	added := 0
	for _, rawGame := range games {
		game := matchMap(rawGame)
		gameID := matchString(game["gameId"])
		if gameID == "" { continue }
		if _, exists := indexed[gameID]; exists { continue }
		record, ok := parseMatchRecord(game, puuid)
		if !ok { continue }
		indexed[gameID] = record
		added++
	}
	metadataChanged := cache.Account != account || cache.Platform != platform
	cache.Account, cache.Platform = account, platform
	if added > 0 {
		cache.Matches = make([]MatchRecord, 0, len(indexed))
		for _, record := range indexed { cache.Matches = append(cache.Matches, record) }
		sort.Slice(cache.Matches, func(i, j int) bool {
			if cache.Matches[i].StartMS == cache.Matches[j].StartMS { return matchIDLess(cache.Matches[i].GameID, cache.Matches[j].GameID) }
			return cache.Matches[i].StartMS > cache.Matches[j].StartMS
		})
		if len(cache.Matches) > matchCacheLimit { cache.Matches = cache.Matches[:matchCacheLimit] }
		cache.FetchedAt = float64(time.Now().UnixNano()) / 1e9
	}
	if added > 0 || metadataChanged {
		if err := writeHexJSON(path, cache); err != nil { return AccountMatchCache{}, 0, fmt.Errorf("persist account match cache: %w", err) }
	}
	if err := s.saveActiveAccountLocked(ActiveMatchAccount{PUUID: puuid, Account: account, Platform: platform}); err != nil {
		return AccountMatchCache{}, 0, err
	}
	return cloneAccountMatchCache(cache), added, nil
}

func parseMatchRecord(game map[string]any, puuid string) (MatchRecord, bool) {
	gameID := matchString(game["gameId"])
	participants := matchSlice(game["participants"])
	identities := matchSlice(game["participantIdentities"])
	var participantID int64
	for _, rawIdentity := range identities {
		identity := matchMap(rawIdentity)
		player := matchMap(identity["player"])
		if matchString(player["puuid"]) == puuid {
			participantID = matchInt(identity["participantId"])
			break
		}
	}
	var mine map[string]any
	if participantID > 0 {
		for _, rawParticipant := range participants {
			participant := matchMap(rawParticipant)
			if matchInt(participant["participantId"]) == participantID { mine = participant; break }
		}
	} else if len(participants) == 1 {
		mine = matchMap(participants[0])
	}
	if gameID == "" || mine == nil { return MatchRecord{}, false }
	stats := matchMap(mine["stats"])
	start := matchInt(game["gameCreation"])
	duration := matchInt(game["gameDuration"])
	return MatchRecord{
		GameID: gameID, StartMS: start, EndMS: start + duration*1000, DurationS: duration,
		GameMode: matchString(game["gameMode"]), GameType: matchString(game["gameType"]),
		QueueID: matchInt(game["queueId"]), ChampionID: matchInt(mine["championId"]),
		Win: matchBool(stats["win"]), Remake: matchBool(stats["gameEndedInEarlySurrender"]),
		Kills: matchInt(stats["kills"]), Deaths: matchInt(stats["deaths"]), Assists: matchInt(stats["assists"]),
	}, true
}

func (s *MatchHistoryStore) ActiveAccount() (ActiveMatchAccount, error) {
	if s == nil { return ActiveMatchAccount{}, errors.New("match history store unavailable") }
	s.mu.Lock(); defer s.mu.Unlock()
	var active ActiveMatchAccount
	data, err := os.ReadFile(s.activePath)
	if errors.Is(err, os.ErrNotExist) { return active, nil }
	if err != nil { return ActiveMatchAccount{}, err }
	if err := json.Unmarshal(data, &active); err != nil { return ActiveMatchAccount{}, err }
	return active, nil
}

func (s *MatchHistoryStore) saveActiveAccountLocked(active ActiveMatchAccount) error {
	path := s.activePath
	var previous ActiveMatchAccount
	if data, err := os.ReadFile(path); err == nil { _ = json.Unmarshal(data, &previous) } else if !errors.Is(err, os.ErrNotExist) { return err }
	if previous.PUUID == active.PUUID && previous.Account == active.Account && previous.Platform == active.Platform { return nil }
	active.UpdatedAt = float64(time.Now().UnixNano()) / 1e9
	return writeHexJSON(path, active)
}

func (s *MatchHistoryStore) SetManualBoundary(puuid string, boundaryMS int64) error {
	path, err := s.accountPath(puuid); if err != nil { return err }
	s.mu.Lock(); defer s.mu.Unlock()
	var cache AccountMatchCache
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) { return err }
	if err == nil {
		if err := json.Unmarshal(data, &cache); err != nil { return err }
	}
	if cache.PUUID != "" && cache.PUUID != puuid { return errors.New("active account cache does not match PUUID") }
	if cache.PUUID == "" { cache = AccountMatchCache{PUUID: puuid, Matches: []MatchRecord{}} }
	if cache.Matches == nil { cache.Matches = []MatchRecord{} }
	cache.ManualBoundaryMS = boundaryMS
	return writeHexJSON(path, cache)
}

func (s *MatchHistoryStore) LoadConfig() (BarConfig, error) {
	if s == nil { return BarConfig{}, errors.New("match history store unavailable") }
	s.mu.Lock(); defer s.mu.Unlock()
	config := DefaultBarConfig()
	data, err := os.ReadFile(s.configPath)
	if errors.Is(err, os.ErrNotExist) { return config, nil }
	if err != nil { return config, err }
	if err := json.Unmarshal(data, &config); err != nil { return DefaultBarConfig(), err }
	return config.Normalized(), nil
}

func (s *MatchHistoryStore) SaveConfig(config BarConfig) (BarConfig, error) {
	if s == nil { return BarConfig{}, errors.New("match history store unavailable") }
	config = config.Normalized()
	s.mu.Lock(); defer s.mu.Unlock()
	if err := writeHexJSON(s.configPath, config); err != nil { return BarConfig{}, err }
	return config, nil
}

func (s *MatchHistoryStore) Snapshot(config BarConfig, lobbyMemberCount *int, status string, busy bool) (BarSnapshot, error) {
	active, err := s.ActiveAccount()
	if err != nil { return BarSnapshot{}, err }
	config = config.Normalized()
	snapshot := BarSnapshot{Games: []BarGame{}, Account: active.Account, Region: regionName(active.Platform), LobbyMemberCount: lobbyMemberCount, Config: config, Status: status, Busy: busy}
	if active.PUUID == "" { return snapshot, nil }
	cache, err := s.LoadAccount(active.PUUID)
	if err != nil { return BarSnapshot{}, err }
	matches := make([]MatchRecord, 0, len(cache.Matches))
	for _, match := range cache.Matches {
		if config.ModeFilter == 1 {
			if !strings.HasPrefix(match.GameMode, "KIWI") { continue }
		} else if match.GameType != "MATCHED_GAME" { continue }
		if cache.ManualBoundaryMS > 0 && match.StartMS < cache.ManualBoundaryMS { continue }
		matches = append(matches, match)
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].StartMS == matches[j].StartMS { return matchIDLess(matches[i].GameID, matches[j].GameID) }
		return matches[i].StartMS < matches[j].StartMS
	})
	batchStart := 0
	for i := 1; i < len(matches); i++ {
		gap := matches[i].StartMS - matches[i-1].EndMS
		if gap > int64(config.BatchGapMin)*60*1000 { batchStart = i }
	}
	currentBatch := matches[batchStart:]
	valid := make([]MatchRecord, 0, len(currentBatch))
	for _, match := range currentBatch { if !match.Remake { valid = append(valid, match) } }
	if len(valid) > config.MaxGames { valid = valid[len(valid)-config.MaxGames:] }
	for _, match := range valid {
		game := BarGame{Win: match.Win, ChampionID: match.ChampionID, K: match.Kills, D: match.Deaths, A: match.Assists, GameID: match.GameID}
		snapshot.Games = append(snapshot.Games, game)
		if match.Win { snapshot.Wins++ } else { snapshot.Losses++ }
	}
	snapshot.FetchedAt = cache.FetchedAt
	return snapshot, nil
}

func decodeMatchJSON(raw []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw)); decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil { return nil, fmt.Errorf("decode match history response: %w", err) }
	return payload, nil
}

func matchMap(value any) map[string]any { result, _ := value.(map[string]any); return result }
func matchSlice(value any) []any { result, _ := value.([]any); return result }
func matchString(value any) string { if value == nil { return "" }; switch typed := value.(type) { case string: return strings.TrimSpace(typed); case json.Number: return typed.String(); case float64: return strconv.FormatInt(int64(typed),10); default: return fmt.Sprint(value) } }
func matchInt(value any) int64 { if value == nil { return 0 }; switch typed := value.(type) { case json.Number: parsed,_:=typed.Int64(); return parsed; case float64: return int64(typed); case int: return int64(typed); case int64: return typed; case string: parsed,_:=strconv.ParseInt(typed,10,64); return parsed; default: return 0 } }
func matchBool(value any) bool { result, _ := value.(bool); return result }
func matchIDLess(left, right string) bool { a,errA:=strconv.ParseInt(left,10,64); b,errB:=strconv.ParseInt(right,10,64); if errA==nil && errB==nil { return a < b }; return left < right }
func cloneAccountMatchCache(cache AccountMatchCache) AccountMatchCache { cache.Matches=append([]MatchRecord(nil),cache.Matches...); if cache.Matches==nil { cache.Matches=[]MatchRecord{} }; return cache }

func regionName(platform string) string {
	regions := map[string]string{
		"HN1":"艾欧尼亚","HN2":"祖安","HN3":"诺克萨斯","HN4":"班德尔城","HN5":"皮尔特沃夫","HN6":"战争学院",
		"HN7":"巨神峰","HN8":"裁决之地","HN9":"裁决之地","HN10":"黑色玫瑰","HN11":"暗影岛","HN12":"钢铁烈阳",
		"HN13":"水晶之痕","HN14":"均衡教派","HN15":"影流","HN16":"守望之海","HN17":"征服之海","HN18":"卡拉曼达",
		"HN19":"皮城警备","BGP1":"男爵领域","BGP2":"峡谷之巅","WT1":"比尔吉沃特","WT2":"德玛西亚",
		"WT3":"弗雷尔卓德","WT4":"无畏先锋","WT5":"恕瑞玛","WT6":"扭曲丛林","WT7":"巨龙之巢",
		"EDU1":"教育网","PBE":"体验服","NJ100":"联盟一区","GZ100":"联盟二区","CQ100":"联盟三区",
		"TJ100":"联盟四区","TJ101":"联盟五区",
	}
	if value, ok := regions[platform]; ok { return value }
	return platform
}
