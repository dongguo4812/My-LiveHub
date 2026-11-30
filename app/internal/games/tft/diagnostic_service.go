package tft

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
		"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/lcu"
)

const tftDiagnosticMatchLimit = 20

type TFTDiagnosticStage struct {
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Status      string   `json:"status"`
	Message     string   `json:"message"`
	HTTPStatus  int      `json:"http_status,omitempty"`
	RecordCount int      `json:"record_count,omitempty"`
	Fields      []string `json:"fields,omitempty"`
}

type TFTDiagnosticQueue struct {
	QueueType    string   `json:"queue_type"`
	Tier         string   `json:"tier,omitempty"`
	Division     string   `json:"division,omitempty"`
	DivisionRawType string `json:"division_raw_type,omitempty"`
	DivisionRawValue string `json:"division_raw_value,omitempty"`
	LeaguePoints int      `json:"league_points,omitempty"`
	Wins         int      `json:"wins,omitempty"`
	Losses       int      `json:"losses,omitempty"`
	Sources      []string `json:"sources,omitempty"`
	Fields       []string `json:"fields,omitempty"`
}

type TFTDiagnosticMatch struct {
	MatchRef    string `json:"match_ref"`
	Placement   int    `json:"placement,omitempty"`
	GameStartMS int64  `json:"game_start_ms,omitempty"`
	DurationMS  int64  `json:"duration_ms,omitempty"`
	QueueID     string `json:"queue_id,omitempty"`
	GameType    string `json:"game_type,omitempty"`
	GameVersion string `json:"game_version,omitempty"`
	SetName     string `json:"set_name,omitempty"`
}

type TFTDiagnosticHistory struct {
	Available         bool                 `json:"available"`
	HTTPStatus        int                  `json:"http_status,omitempty"`
	RecordCount       int                  `json:"record_count"`
	ValidPlacements   int                  `json:"valid_placements"`
	UnknownPlacements int                  `json:"unknown_placements"`
	Matches           []TFTDiagnosticMatch `json:"matches,omitempty"`
	Fields            []string             `json:"fields,omitempty"`
	NextPageCount     int                  `json:"next_page_count,omitempty"`
	NextPageMatches   []TFTDiagnosticMatch `json:"next_page_matches,omitempty"`
	UniqueRecordCount int                  `json:"unique_record_count,omitempty"`
	DuplicateIDs      int                  `json:"duplicate_ids,omitempty"`
	PaginationChecked bool                 `json:"pagination_checked"`
	PaginationSucceeded bool               `json:"pagination_succeeded"`
	PaginationMessage string               `json:"pagination_message,omitempty"`
}

type TFTDiagnosticQueueMetadata struct {
	QueueID string `json:"queue_id"`
	Mode string `json:"mode,omitempty"`
	Status string `json:"status"`
	HTTPStatus int `json:"http_status,omitempty"`
	Name string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	QueueType string `json:"queue_type,omitempty"`
	GameMode string `json:"game_mode,omitempty"`
	QueueAvailability string `json:"queue_availability,omitempty"`
	Source string `json:"source,omitempty"`
	Fields []string `json:"fields,omitempty"`
}

type TFTDiagnosticQueueCatalog struct {
	Status string `json:"status"`
	HTTPStatus int `json:"http_status,omitempty"`
	Message string `json:"message,omitempty"`
}

type TFTDiagnosticClientRegion struct {
	Region string `json:"region,omitempty"`
	Locale string `json:"locale,omitempty"`
}

type TFTDiagnosticComparison struct {
	Compared bool `json:"compared"`
	Matched int `json:"matched"`
	LCUOnly int `json:"lcu_only"`
	SGPOnly int `json:"sgp_only"`
	PlacementMismatch int `json:"placement_mismatch"`
	TimestampMismatch int `json:"timestamp_mismatch"`
}

type TFTDiagnosticReport struct {
	GeneratedAt  string                `json:"generated_at"`
	Overall      string                `json:"overall"`
	AccountAlias string                `json:"account_alias,omitempty"`
	Stages       []TFTDiagnosticStage  `json:"stages"`
	RankedQueues  []TFTDiagnosticQueue  `json:"ranked_queues,omitempty"`
	ClientRegion *TFTDiagnosticClientRegion `json:"client_region,omitempty"`
	QueueCatalog TFTDiagnosticQueueCatalog `json:"queue_catalog"`
	QueueMetadata []TFTDiagnosticQueueMetadata `json:"queue_metadata,omitempty"`
	LCUHistory    TFTDiagnosticHistory `json:"lcu_history"`
	SGPHistory    TFTDiagnosticHistory `json:"sgp_history"`
	Comparison    TFTDiagnosticComparison `json:"comparison"`
}

type tftHTTPResult struct {
	Status int
	Body   []byte
}

type tftMatchInternal struct {
	ID          string
	Placement   int
	GameStartMS int64
	DurationMS  int64
	QueueID     string
	GameVersion string
	SetName     string
}

type TFTDiagnosticService struct {
	lcu *lcu.Service
}

func NewTFTDiagnosticService(service *lcu.Service) *TFTDiagnosticService {
	return &TFTDiagnosticService{lcu: service}
}

// RunTFTDiagnostic performs one bounded, read-only inspection. Credentials and
// raw account identifiers remain inside this call and are never returned.
func (s *TFTDiagnosticService) RunTFTDiagnostic() (*TFTDiagnosticReport, error) {
	if s == nil {
		return nil, errors.New("TFT 诊断服务不可用")
	}
	report := &TFTDiagnosticReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Overall:     "partial",
		Stages:      make([]TFTDiagnosticStage, 0, 9),
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, errors.New("无法初始化本次诊断的脱敏标识")
	}
	accountAlias := make([]byte, 4)
	if _, err := rand.Read(accountAlias); err != nil {
		return nil, errors.New("无法初始化本次诊断的脱敏标识")
	}
	report.AccountAlias = "local-" + hex.EncodeToString(accountAlias)

	if s.lcu == nil {
		addTFTStage(report, "lcu_credentials", "LCU 凭据发现", "failed", "共享 LCU 服务不可用", 0, nil)
		report.Overall = "failed"
		return report, nil
	}
	lcuState := s.lcu.Snapshot()
	if !lcuState.Available {
		message := lcuState.Message
		if message == "" { message = "共享 LCU 服务尚未识别到客户端" }
		addTFTStage(report, "lcu_credentials", "LCU 凭据发现", "failed", message, 0, nil)
		report.Overall = "failed"
		return report, nil
	}
	addTFTStage(report, "lcu_credentials", "LCU 凭据发现", "success", "已复用应用级 LCU 会话（凭据未返回或保存）", 0, nil)
	report.Stages[len(report.Stages)-1].Fields = []string{"credential_source:" + lcuState.Source}
	lcuRequest := func(path string) (tftHTTPResult, error) {
		result, requestErr := s.lcu.Get(context.Background(), path)
		if requestErr != nil && result.Status >= 400 {
			requestErr = tftHTTPStatusError{status: result.Status}
		}
		return tftHTTPResult{Status: result.Status, Body: result.Body}, requestErr
	}

	// Resolve metadata for the full current catalog and every observed queue ID
	// only after SGP history is available. Historical lookups are labeled
	// separately and can never satisfy full-catalog coverage.
	defer func() {
		report.QueueMetadata, report.QueueCatalog = inspectTFTQueueMetadata(lcuRequest, report.LCUHistory, report.SGPHistory)
		status, message, httpStatus := tftQueueMetadataStage(report.QueueMetadata, report.QueueCatalog)
		addTFTStage(report, "queue_metadata", "国服目标队列元数据核验", status, message, httpStatus, nil)
		report.Stages[len(report.Stages)-1].RecordCount = len(report.QueueMetadata)
		finalizeTFTReport(report)
	}()

	riotResult, riotErr := s.lcu.GetRiotClient(context.Background(), "/riotclient/region-locale")
	regionResult := tftHTTPResult{Status: riotResult.Status, Body: riotResult.Body}
	regionErr := riotErr
	if regionErr != nil && regionResult.Status >= 400 { regionErr = tftHTTPStatusError{status: regionResult.Status} }
	if regionErr != nil {
		addTFTStage(report, "client_region", "客户端区域与语言", "warning", safeTFTRequestError(regionErr), tftHTTPStatus(regionErr), nil)
	} else if regionJSON, regionDecodeErr := decodeTFTJSON(regionResult.Body); regionDecodeErr != nil {
		addTFTStage(report, "client_region", "客户端区域与语言", "warning", "区域响应不是有效 JSON", regionResult.Status, nil)
	} else {
		region := TFTDiagnosticClientRegion{
			Region: tftSafeDiagnosticLabel(tftString(regionJSON, "region")),
			Locale: tftSafeDiagnosticLabel(tftString(regionJSON, "locale")),
		}
		if region.Region != "" || region.Locale != "" {
			report.ClientRegion = &region
			fields := []string{}
			if region.Region != "" { fields = append(fields, "region:"+region.Region) }
			if region.Locale != "" { fields = append(fields, "locale:"+region.Locale) }
			addTFTStage(report, "client_region", "客户端区域与语言", "success", "已读取 Riot Client 区域与语言标识；该信息独立于排位 division 字段", regionResult.Status, fields)
		} else {
			addTFTStage(report, "client_region", "客户端区域与语言", "warning", "区域响应未提供可识别的 region/locale", regionResult.Status, tftTopLevelFields(regionJSON))
		}
	}

	summonerResult, err := lcuRequest("/lol-summoner/v1/current-summoner")
	if err != nil {
		addTFTStage(report, "current_summoner", "当前账号", "failed", safeTFTRequestError(err), tftHTTPStatus(err), nil)
		report.Overall = "partial"
		return report, nil
	}
	summonerJSON, err := decodeTFTJSON(summonerResult.Body)
	if err != nil {
		addTFTStage(report, "current_summoner", "当前账号", "failed", "响应不是有效 JSON", summonerResult.Status, nil)
		return report, nil
	}
	puuid := tftString(summonerJSON, "puuid")
	addTFTStage(report, "current_summoner", "当前账号", map[bool]string{true:"success",false:"failed"}[puuid!=""], map[bool]string{true:"已获取当前账号标识，原始标识仅用于本次内存匹配",false:"响应中没有 puuid 字段"}[puuid!=""], summonerResult.Status, tftTopLevelFields(summonerJSON))
	if puuid == "" {
		return report, nil
	}

	rankedResult, rankedErr := lcuRequest("/lol-ranked/v1/current-ranked-stats")
	if rankedErr != nil {
		addTFTStage(report, "ranked", "TFT 排位数据", "failed", safeTFTRequestError(rankedErr), tftHTTPStatus(rankedErr), nil)
	} else if rankedJSON, decodeErr := decodeTFTJSON(rankedResult.Body); decodeErr != nil {
		addTFTStage(report, "ranked", "TFT 排位数据", "failed", "响应不是有效 JSON", rankedResult.Status, nil)
	} else {
		report.RankedQueues = parseTFTRankedQueues(rankedJSON)
		state, message := validateTFTRankedQueueDiagnostics(report.RankedQueues)

		addTFTStage(report, "ranked", "TFT 排位数据", state, message, rankedResult.Status, tftTopLevelFields(rankedJSON))
		report.Stages[len(report.Stages)-1].RecordCount = len(report.RankedQueues)
	}

	lcuHistoryResult, historyErr := lcuRequest("/lol-match-history/v1/products/tft/" + url.PathEscape(puuid) + "/matches")
	if historyErr != nil {
		addTFTStage(report, "lcu_history", "LCU TFT 对局历史", "failed", safeTFTRequestError(historyErr), tftHTTPStatus(historyErr), nil)
	} else if historyJSON, decodeErr := decodeTFTJSON(lcuHistoryResult.Body); decodeErr != nil {
		addTFTStage(report, "lcu_history", "LCU TFT 对局历史", "failed", "响应不是有效 JSON", lcuHistoryResult.Status, nil)
	} else {
		report.LCUHistory = summarizeTFTMatches(historyJSON, puuid, salt)
		report.LCUHistory.Available = true
		report.LCUHistory.HTTPStatus = lcuHistoryResult.Status
		addTFTStage(report, "lcu_history", "LCU TFT 对局历史", "success", "已读取并脱敏提取对局字段；该 LCU 路径未暴露 startIndex/count，记录数为服务端默认返回窗口", lcuHistoryResult.Status, report.LCUHistory.Fields)
		report.Stages[len(report.Stages)-1].RecordCount = report.LCUHistory.RecordCount
	}

	sessionResult, sessionErr := lcuRequest("/lol-league-session/v1/league-session-token")
	if sessionErr != nil {
		addTFTStage(report, "sgp_session_token", "SGP 会话令牌", "failed", safeTFTRequestError(sessionErr), tftHTTPStatus(sessionErr), nil)
		return report, nil
	}
	sessionToken := tftDecodeString(sessionResult.Body)
	if sessionToken == "" {
		addTFTStage(report, "sgp_session_token", "SGP 会话令牌", "failed", "LCU 响应中没有有效的 league-session-token", sessionResult.Status, nil)
		return report, nil
	}
	addTFTStage(report, "sgp_session_token", "SGP 会话令牌", "success", "已从 LCU 获取短期 League Session Token（仅保留在内存中，不会导出）", sessionResult.Status, []string{"token:present"})

	// The Unreal TFT client uses the League Edge URL and League Session Token.
	// Keep the namespace endpoint as a compatibility fallback for older clients.
	edgeResult, edgeErr := lcuRequest("/lol-client-config/v3/client-config/lol.client_settings.league_edge.url")
	sgpBase := ""
	settingsHTTPStatus := 0
	settingsSource := "league_edge_endpoint"
	if edgeErr == nil {
		sgpBase = tftDecodeString(edgeResult.Body)
		settingsHTTPStatus = edgeResult.Status
	}
	if !validTFTSGPBase(sgpBase) {
		settingsResult, settingsErr := lcuRequest("/client-config/v2/namespace/lol.client_settings")
		if settingsErr != nil {
			addTFTStage(report, "client_settings", "SGP 路由配置", "failed", safeTFTRequestError(settingsErr), tftHTTPStatus(settingsErr), nil)
			return report, nil
		}
		settingsJSON, decodeErr := decodeTFTJSON(settingsResult.Body)
		if decodeErr != nil {
			addTFTStage(report, "client_settings", "SGP 路由配置", "failed", "响应不是有效 JSON", settingsResult.Status, nil)
			return report, nil
		}
		leagueEdge := tftString(settingsJSON, "lol.client_settings.league_edge.url")
		accountEdge := tftString(settingsJSON, "lol.client_settings.account_verification_edge.url")
		if leagueEdge == "" { leagueEdge = tftFindNestedString(settingsJSON, "league_edge", "url") }
		if accountEdge == "" { accountEdge = tftFindNestedString(settingsJSON, "account_verification_edge", "url") }
		sgpBase = leagueEdge
		if sgpBase == "" { sgpBase = accountEdge }
		settingsHTTPStatus = settingsResult.Status
		settingsSource = "namespace_fallback"
	}
	if !validTFTSGPBase(sgpBase) {
		addTFTStage(report, "client_settings", "SGP 路由配置", "failed", "LCU 客户端配置中未找到有效的 HTTPS League Edge SGP 路由", settingsHTTPStatus, nil)
		return report, nil
	}
	addTFTStage(report, "client_settings", "SGP 路由配置", "success", "已从 LCU 客户端配置动态解析 League Edge SGP 路由域名", settingsHTTPStatus, []string{"source:" + settingsSource})

	sgpClient := &http.Client{Transport:&http.Transport{Proxy:nil}, Timeout:9*time.Second}
	defer sgpClient.CloseIdleConnections()
	sgpPath := "/match-history-query/v1/products/tft/player/" + url.PathEscape(puuid) + "/SUMMARY?startIndex=0&count=" + strconv.Itoa(tftDiagnosticMatchLimit)
	sgpResult, sgpErr := tftGetJSON(sgpClient, strings.TrimRight(sgpBase, "/")+sgpPath, "", sessionToken, 9*time.Second)
	if sgpErr != nil {
		addTFTStage(report, "sgp_history", "SGP TFT 对局历史", "failed", safeTFTRequestError(sgpErr), tftHTTPStatus(sgpErr), nil)
		return report, nil
	}
	sgpJSON, err := decodeTFTJSON(sgpResult.Body)
	if err != nil {
		addTFTStage(report, "sgp_history", "SGP TFT 对局历史", "failed", "响应不是有效 JSON", sgpResult.Status, nil)
		return report, nil
	}
	report.SGPHistory = summarizeTFTMatches(sgpJSON, puuid, salt)
	report.SGPHistory.Available = true
	report.SGPHistory.HTTPStatus = sgpResult.Status
	report.SGPHistory.UniqueRecordCount = report.SGPHistory.RecordCount
	if report.SGPHistory.RecordCount == tftDiagnosticMatchLimit {
		nextPath := "/match-history-query/v1/products/tft/player/" + url.PathEscape(puuid) + "/SUMMARY?startIndex=" + strconv.Itoa(tftDiagnosticMatchLimit) + "&count=" + strconv.Itoa(tftDiagnosticMatchLimit)
		nextResult, nextErr := tftGetJSON(sgpClient, strings.TrimRight(sgpBase, "/")+nextPath, "", sessionToken, 9*time.Second)
		report.SGPHistory.PaginationChecked = true
		if nextErr != nil {
			report.SGPHistory.PaginationMessage = safeTFTRequestError(nextErr)
		} else if nextJSON, nextDecodeErr := decodeTFTJSON(nextResult.Body); nextDecodeErr != nil {
			report.SGPHistory.PaginationMessage = "第二页响应不是有效 JSON"
		} else {
			nextMatches := summarizeTFTMatches(nextJSON, puuid, salt)
			report.SGPHistory.NextPageCount = nextMatches.RecordCount
			report.SGPHistory.NextPageMatches = nextMatches.Matches
			report.SGPHistory.DuplicateIDs = countTFTDuplicateIDs(sgpJSON, nextJSON)
			report.SGPHistory.UniqueRecordCount += nextMatches.RecordCount - report.SGPHistory.DuplicateIDs
			report.SGPHistory.PaginationSucceeded = true
			report.SGPHistory.PaginationMessage = fmt.Sprintf("已成功读取第二页；两页共 %d 条，跨页重复 %d 条", report.SGPHistory.RecordCount+nextMatches.RecordCount, report.SGPHistory.DuplicateIDs)
		}
	} else {
		report.SGPHistory.PaginationChecked = true
		report.SGPHistory.PaginationSucceeded = true
		report.SGPHistory.UniqueRecordCount = report.SGPHistory.RecordCount
		report.SGPHistory.PaginationMessage = "第一页返回不足 20 场，未继续请求"
	}
	if report.LCUHistory.Available {
		report.Comparison = compareTFTMatchHistories(report.LCUHistory, report.SGPHistory)
	}
	paginationStatus, paginationMessage := tftPaginationStage(report.SGPHistory)
	addTFTStage(report, "sgp_history", "SGP TFT 对局历史", paginationStatus, paginationMessage, sgpResult.Status, report.SGPHistory.Fields)
	report.Stages[len(report.Stages)-1].RecordCount = report.SGPHistory.UniqueRecordCount
	return report, nil
}

func tftPaginationStage(history TFTDiagnosticHistory) (string, string) {
	if !history.PaginationChecked || !history.PaginationSucceeded {
		return "warning", "第一页成功，但分页验证未完整成功："+history.PaginationMessage
	}
	return "success", "已读取 SUMMARY 并完成分页检查："+history.PaginationMessage
}

func inspectTFTQueueMetadata(request func(string) (tftHTTPResult, error), histories ...TFTDiagnosticHistory) ([]TFTDiagnosticQueueMetadata, TFTDiagnosticQueueCatalog) {
	resultsByID := make(map[string]TFTDiagnosticQueueMetadata)
	catalogResult := TFTDiagnosticQueueCatalog{Status: "failed"}
	targetNames := map[string]bool{
		"云顶之弈（自然之力 匹配 BETA测试）": true,
		"自然之力匹配（BETA）": true,
		"自然之力排位": true,
		"双人作战": true,
	}

	// Read the complete queue catalog first. This finds supported queues even
	// when the player has not recently played one of them.
	catalog, catalogErr := request("/lol-game-queues/v1/queues")
	if catalogErr != nil {
		catalogResult.HTTPStatus = tftHTTPStatus(catalogErr)
		catalogResult.Message = safeTFTRequestError(catalogErr)
	} else {
		catalogResult.HTTPStatus = catalog.Status
		decoded, decodeErr := decodeTFTJSON(catalog.Body)
		queues, ok := decoded.([]any)
		if decodeErr != nil || !ok {
			catalogResult.Message = "完整队列目录响应不是 JSON 数组"
		} else {
			catalogResult.Status = "available"
			catalogResult.Message = "已成功读取 LCU 完整队列目录"
			for _, raw := range queues {
				object, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				item := tftQueueMetadataFromObject(object, "")
				item.HTTPStatus = catalog.Status
				item.Source = "catalog"
				if item.GameMode != "TFT" || !targetNames[item.Name] {
					continue
				}
				if id := tftInt(object, "id"); id > 0 {
					item.QueueID = strconv.Itoa(id)
				} else if id := tftInt(object, "queueId"); id > 0 {
					item.QueueID = strconv.Itoa(id)
				}
				if item.QueueID != "" {
					resultsByID[item.QueueID] = item
				}
			}
		}
	}

	ids := make(map[string]struct{})
	for _, history := range histories {
		matches := append(append([]TFTDiagnosticMatch{}, history.Matches...), history.NextPageMatches...)
		for _, match := range matches {
			if match.QueueID != "" {
				ids[match.QueueID] = struct{}{}
			}
		}
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	if len(ordered) > tftDiagnosticMatchLimit {
		ordered = ordered[:tftDiagnosticMatchLimit]
	}
	for _, id := range ordered {
		if _, exists := resultsByID[id]; exists {
			continue
		}
		item := TFTDiagnosticQueueMetadata{QueueID: id, Status: "failed"}
		response, err := request("/lol-game-queues/v1/queues/" + url.PathEscape(id))
		if err != nil {
			item.HTTPStatus = tftHTTPStatus(err)
			resultsByID[id] = item
			continue
		}
		item = tftQueueMetadataFromResponse(id, response)
		item.Source = "history"
		resultsByID[id] = item
	}

	ordered = ordered[:0]
	for id := range resultsByID {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	results := make([]TFTDiagnosticQueueMetadata, 0, len(ordered))
	for _, id := range ordered {
		results = append(results, resultsByID[id])
	}
	return results, catalogResult
}

func tftQueueMetadataFromResponse(id string, response tftHTTPResult) TFTDiagnosticQueueMetadata {
	item := TFTDiagnosticQueueMetadata{QueueID: id, Status: "failed", HTTPStatus: response.Status}
	decoded, decodeErr := decodeTFTJSON(response.Body)
	object, ok := decoded.(map[string]any)
	if decodeErr != nil || !ok {
		return item
	}
	item = tftQueueMetadataFromObject(object, id)
	item.HTTPStatus = response.Status
	return item
}

func tftQueueMetadataFromObject(object map[string]any, id string) TFTDiagnosticQueueMetadata {
	item := TFTDiagnosticQueueMetadata{QueueID: id, Status: "available"}
	item.Name = firstTFTString(object, "name", "queueName")
	item.Description = firstTFTString(object, "description")
	item.QueueType = firstTFTString(object, "queueType", "queue_type")
	item.GameMode = firstTFTString(object, "gameMode", "game_mode")
	item.QueueAvailability = firstTFTString(object, "queueAvailability", "queue_availability")
	for _, key := range []string{"name", "description", "queueType", "gameMode", "queueAvailability"} {
		if _, exists := object[key]; exists {
			item.Fields = append(item.Fields, key)
		}
	}
	item.Mode = classifyTFTQueueMetadata(item)
	return item
}

// tftQueueMetadataStage requires all three supported CN queues to be
// present in the complete LCU catalog and explicitly available. History
// fallback records alone cannot satisfy catalog coverage.
func tftQueueMetadataStage(items []TFTDiagnosticQueueMetadata, catalog TFTDiagnosticQueueCatalog) (string, string, int) {
	found := map[string]bool{"match": false, "ranked": false, "double_up": false}
	missing := make([]string, 0, 3)
	httpStatus := catalog.HTTPStatus
	catalogFailed := catalog.Status != "available" || catalog.HTTPStatus < 200 || catalog.HTTPStatus >= 300
	for _, item := range items {
		if httpStatus == 0 && item.HTTPStatus != 0 { httpStatus = item.HTTPStatus }
		if item.Source != "catalog" || item.Status != "available" || item.HTTPStatus < 200 || item.HTTPStatus >= 300 ||
			!strings.EqualFold(strings.TrimSpace(item.GameMode), "TFT") ||
			!strings.EqualFold(strings.TrimSpace(item.QueueAvailability), "available") {
			continue
		}
		switch {
		case item.Name == "云顶之弈（自然之力 匹配 BETA测试）" && item.Description == "自然之力 匹配(BETA)" && item.Mode == TFTQueueModeSolo:
			found["match"] = true
		case item.Name == "自然之力匹配（BETA）" && item.Mode == TFTQueueModeSolo:
			found["match"] = true
		case item.Name == "自然之力排位" && item.Mode == TFTQueueModeSolo:
			found["ranked"] = true
		case item.Name == "双人作战" && item.Mode == TFTQueueModeDoubleUp:
			found["double_up"] = true
		}
	}
	labels := []struct{ key, label string }{
		{"match", "自然之力匹配"}, {"ranked", "自然之力排位"}, {"double_up", "双人作战"},
	}
	for _, entry := range labels {
		if !found[entry.key] { missing = append(missing, entry.label) }
	}
	if catalogFailed || len(missing) > 0 {
		message := "国服 LCU 完整队列目录尚未完整确认"
		if catalog.Message != "" { message += "；" + catalog.Message }
		if len(missing) > 0 { message += "；缺少或不可用：" + strings.Join(missing, "、") }
		if catalogFailed && catalog.Message == "" { message += "；完整目录请求失败或响应格式无效" }
		return "warning", message + "；未确认的队列不得纳入战绩统计", httpStatus
	}
	return "success", "国服 LCU 完整队列目录已确认自然之力匹配、自然之力排位和双人作战均可用", httpStatus
}

func finalizeTFTReport(report *TFTDiagnosticReport) *TFTDiagnosticReport {
	success, failed := 0, 0
	for _, stage := range report.Stages {
		if stage.Status == "success" { success++ }
		if stage.Status == "failed" || stage.Status == "warning" { failed++ }
	}
	switch {
	case success == 0: report.Overall = "failed"
	case failed > 0: report.Overall = "partial"
	default: report.Overall = "success"
	}
	return report
}

func addTFTStage(report *TFTDiagnosticReport, key, title, status, message string, httpStatus int, fields []string) {
	report.Stages = append(report.Stages, TFTDiagnosticStage{Key:key, Title:title, Status:status, Message:message, HTTPStatus:httpStatus, Fields:fields})
}

func boolField(value bool) string {
	if value { return "present" }
	return "missing"
}

func tftGetJSON(client *http.Client, target, username, password string, timeout time.Duration) (tftHTTPResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil { return tftHTTPResult{}, errors.New("请求地址无效") }
	req.Header.Set("Accept", "application/json")
	if username != "" { req.SetBasicAuth(username, password) } else { req.Header.Set("Authorization", "Bearer "+password) }
	response, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) { return tftHTTPResult{}, errors.New("请求超时") }
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() { return tftHTTPResult{}, errors.New("网络请求超时") }
		return tftHTTPResult{}, errors.New("无法连接目标服务")
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if readErr != nil { return tftHTTPResult{Status:response.StatusCode}, errors.New("读取响应失败") }
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return tftHTTPResult{Status:response.StatusCode}, tftHTTPStatusError{status:response.StatusCode}
	}
	return tftHTTPResult{Status:response.StatusCode, Body:body}, nil
}

type tftHTTPStatusError struct { status int }

func (e tftHTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP_STATUS_%d", e.status)
}

func tftHTTPStatus(err error) int {
	var statusErr tftHTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.status
	}
	return 0
}

func safeTFTRequestError(err error) string {
	if err == nil { return "" }
	message := err.Error()
	if strings.HasPrefix(message, "HTTP_STATUS_") { return "接口返回 HTTP " + strings.TrimPrefix(message, "HTTP_STATUS_") }
	return message
}

func tftDecodeString(raw []byte) string {
	var value any
	if json.Unmarshal(raw, &value) == nil {
		if result, ok := value.(string); ok {
			return strings.TrimSpace(result)
		}
		if object, ok := value.(map[string]any); ok {
			for _, key := range []string{"token", "leagueSessionToken", "url"} {
				if result := tftString(object, key); result != "" {
					return strings.TrimSpace(result)
				}
			}
		}
	}
	return strings.TrimSpace(string(raw))
}

func decodeTFTJSON(raw []byte) (any, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil { return nil, err }
	return value, nil
}

func tftString(value any, key string) string {
	object, ok := value.(map[string]any)
	if !ok { return "" }
	if v, ok := object[key]; ok {
		switch typed := v.(type) {
		case string: return typed
		case json.Number: return typed.String()
		case float64: return strconv.FormatInt(int64(typed), 10)
		}
	}
	return ""
}

func tftTopLevelFields(value any) []string {
	object, ok := value.(map[string]any)
	if !ok { return []string{"response_type:" + fmt.Sprintf("%T", value)} }
	fields := make([]string, 0, len(object))
	for key := range object { fields = append(fields, key) }
	sort.Strings(fields)
	if len(fields) > 40 { fields = fields[:40] }
	return fields
}

func tftFindNestedString(value any, objectKey, valueKey string) string {
	object, ok := value.(map[string]any)
	if !ok { return "" }
	for key, child := range object {
		if strings.Contains(strings.ToLower(key), objectKey) {
			if nested, ok := child.(map[string]any); ok {
				if result, ok := nested[valueKey].(string); ok { return result }
			}
		}
		if result := tftFindNestedString(child, objectKey, valueKey); result != "" { return result }
	}
	return ""
}

func validTFTSGPBase(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" || net.ParseIP(host) != nil {
		return false
	}
	for _, suffix := range []string{"qq.com", "riotgames.com", "leagueoflegends.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}


// validateTFTRankedQueueDiagnostics verifies the two supported ranked queues
// independently. A missing queue or incomplete fields is a warning, not an
// inferred unranked result.
func validateTFTRankedQueueDiagnostics(queues []TFTDiagnosticQueue) (string, string) {
	byType := make(map[string]TFTDiagnosticQueue, len(queues))
	for _, queue := range queues {
		byType[queue.QueueType] = queue
	}
	issues := make([]string, 0, 2)

	standard, standardExists := byType["RANKED_TFT"]
	if !standardExists {
		issues = append(issues, "排位接口未返回 RANKED_TFT；不能确认标准单人排位的段位数据")
	} else if standard.Tier == "" || !containsString(standard.Fields, "tier") ||
		!containsString(standard.Fields, "leaguePoints") {
		issues = append(issues, "RANKED_TFT 的 tier 或 leaguePoints 字段不完整；不能宣称标准单人排位段位已验证")
	}

	doubleUp, doubleUpExists := byType["RANKED_TFT_DOUBLE_UP"]
	if !doubleUpExists {
		issues = append(issues, "排位接口未返回 RANKED_TFT_DOUBLE_UP；双人作战暂未验证")
	} else if doubleUp.Tier != "" || containsString(doubleUp.Fields, "tier") ||
		containsString(doubleUp.Fields, "leaguePoints") {
		if doubleUp.Tier == "" || !containsString(doubleUp.Fields, "tier") ||
			!containsString(doubleUp.Fields, "leaguePoints") {
			issues = append(issues, "RANKED_TFT_DOUBLE_UP 的 tier 或 leaguePoints 字段不完整")
		}
	}
	if len(issues) > 0 {
		return "warning", strings.Join(issues, "；")
	}
	if doubleUp.Tier == "" {
		// An empty DOUBLE_UP placeholder (for example division=NA and no
		// tier/leaguePoints) means this account has no sample to validate.
		return "success", "标准单人排位已返回有效 tier/leaguePoints 字段；双人作战当前没有可验证的段位样本，单独标记为未验证，不判定为接口故障"
	}
	return "success", "标准单人排位与双人作战排位均已返回有效 tier/leaguePoints 字段"
}
func tftSafeDiagnosticLabel(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 32 { value = value[:32] }
	for _, r := range value {
		if !(r >= 'A' && r <= 'Z') && !(r >= 'a' && r <= 'z') &&
			!(r >= '0' && r <= '9') && r != '_' && r != '-' { return "" }
	}
	return value
}

func normalizeTFTDivision(value string) string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "I", "II", "III", "IV": return strings.ToUpper(strings.TrimSpace(value))
	default: return ""
	}
}

func tftSafeRankRawValue(value any) string {
	raw, ok := value.(string)
	if !ok {
		return ""
	}
	raw = strings.TrimSpace(raw)
	if len(raw) > 32 {
		raw = raw[:32]
	}
	for _, r := range raw {
		if !(r >= 'A' && r <= 'Z') && !(r >= 'a' && r <= 'z') &&
			!(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return ""
		}
	}
	return raw
}

func parseTFTRankedQueues(value any) []TFTDiagnosticQueue {
	byType := make(map[string]TFTDiagnosticQueue)
	appendQueue := func(queueType, source string, raw any) {
		item, ok := raw.(map[string]any)
		if !ok || !strings.HasPrefix(queueType, "RANKED_TFT") { return }
		candidate := TFTDiagnosticQueue{
			QueueType: queueType, Tier: tftString(item, "tier"), Division: normalizeTFTDivision(tftString(item, "division")),
			DivisionRawType: fmt.Sprintf("%T", item["division"]), DivisionRawValue: tftSafeRankRawValue(item["division"]),
			LeaguePoints: tftInt(item, "leaguePoints"), Wins: tftInt(item, "wins"), Losses: tftInt(item, "losses"),
			Sources: []string{source},
		}
		if candidate.Tier != "" { candidate.Fields = append(candidate.Fields, "tier") }
		if candidate.Division != "" { candidate.Fields = append(candidate.Fields, "division") }
		for _, key := range []string{"leaguePoints", "wins", "losses"} {
			if tftHasNumericField(item, key) { candidate.Fields = append(candidate.Fields, key) }
		}
		if existing, exists := byType[queueType]; exists {
			if existing.Tier == "" { existing.Tier = candidate.Tier }
			if existing.Division == "" { existing.Division = candidate.Division }
			if existing.DivisionRawType == "<nil>" && candidate.DivisionRawType != "<nil>" { existing.DivisionRawType = candidate.DivisionRawType }
			if existing.DivisionRawValue == "" { existing.DivisionRawValue = candidate.DivisionRawValue }
			if !containsString(existing.Fields, "leaguePoints") && containsString(candidate.Fields, "leaguePoints") { existing.LeaguePoints = candidate.LeaguePoints }
			if !containsString(existing.Fields, "wins") && containsString(candidate.Fields, "wins") { existing.Wins = candidate.Wins }
			if !containsString(existing.Fields, "losses") && containsString(candidate.Fields, "losses") { existing.Losses = candidate.Losses }
			for _, field := range candidate.Fields { if !containsString(existing.Fields, field) { existing.Fields = append(existing.Fields, field) } }
			if !containsString(existing.Sources, source) { existing.Sources = append(existing.Sources, source) }
			byType[queueType] = existing
			return
		}
		byType[queueType] = candidate
	}
	if object, ok := value.(map[string]any); ok {
		if queueMap, ok := object["queueMap"].(map[string]any); ok {
			for _, name := range []string{"RANKED_TFT", "RANKED_TFT_TURBO", "RANKED_TFT_DOUBLE_UP"} {
				appendQueue(name, "queueMap", queueMap[name])
			}
		}
		if list, ok := object["queues"].([]any); ok {
			for _, raw := range list {
				item, ok := raw.(map[string]any); if !ok { continue }
				appendQueue(tftString(item, "queueType"), "queues", item)
			}
		}
	}
	order := []string{"RANKED_TFT", "RANKED_TFT_TURBO", "RANKED_TFT_DOUBLE_UP"}
	queues := make([]TFTDiagnosticQueue, 0, len(byType))
	for _, name := range order { if queue, ok := byType[name]; ok { queues = append(queues, queue) } }
	return queues
}

func containsString(values []string, target string) bool {
	for _, value := range values { if value == target { return true } }
	return false
}

func tftHasNumericField(object map[string]any, key string) bool {
	value, exists := object[key]
	if !exists || value == nil { return false }
	switch typed := value.(type) {
	case float64, int, int64, json.Number:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return err == nil
	default:
		return false
	}
}

func tftInt(value any, key string) int {
	object, ok := value.(map[string]any); if !ok { return 0 }
	switch v := object[key].(type) {
	case float64: return int(v)
	case json.Number: n,_ := v.Int64(); return int(n)
	case string: n,_ := strconv.Atoi(v); return n
	}
	return 0
}

func compareTFTMatchHistories(lcu, sgp TFTDiagnosticHistory) TFTDiagnosticComparison {
	result := TFTDiagnosticComparison{Compared:lcu.Available && sgp.Available}
	if !result.Compared { return result }
	lcuMatches := make(map[string]TFTDiagnosticMatch, len(lcu.Matches))
	sgpMatches := make(map[string]TFTDiagnosticMatch, len(sgp.Matches))
	for _, match := range lcu.Matches { if match.MatchRef != "" && match.MatchRef != "unknown" { lcuMatches[match.MatchRef] = match } }
	for _, match := range append(append([]TFTDiagnosticMatch{}, sgp.Matches...), sgp.NextPageMatches...) {
		if match.MatchRef != "" && match.MatchRef != "unknown" { sgpMatches[match.MatchRef] = match }
	}
	for ref, lcuMatch := range lcuMatches {
		sgpMatch, ok := sgpMatches[ref]
		if !ok { result.LCUOnly++; continue }
		result.Matched++
		if lcuMatch.Placement > 0 && sgpMatch.Placement > 0 && lcuMatch.Placement != sgpMatch.Placement { result.PlacementMismatch++ }
		if lcuMatch.GameStartMS > 0 && sgpMatch.GameStartMS > 0 {
			delta := lcuMatch.GameStartMS - sgpMatch.GameStartMS
			if delta < 0 { delta = -delta }
			if delta > 60_000 { result.TimestampMismatch++ }
		}
	}
	for ref := range sgpMatches { if _, ok := lcuMatches[ref]; !ok { result.SGPOnly++ } }
	return result
}

func summarizeTFTMatches(value any, puuid string, salt []byte) TFTDiagnosticHistory {
	history := TFTDiagnosticHistory{Matches:make([]TFTDiagnosticMatch,0,tftDiagnosticMatchLimit)}
	games := findTFTGames(value)
	history.RecordCount = len(games)
	fields := make(map[string]struct{})
	for _, rawGame := range games {
		game := rawGame
		if wrapped, ok := rawGame.(map[string]any); ok {
			if inner, exists := wrapped["json"]; exists { if _, ok := inner.(map[string]any); ok { game = inner } }
		}
		object, ok := game.(map[string]any); if !ok { continue }
		for key := range object { fields[key] = struct{}{} }
		participants, _ := object["participants"].([]any)
		placement := 0
		for _, rawParticipant := range participants {
			participant, ok := rawParticipant.(map[string]any); if !ok { continue }
			if tftString(participant,"puuid") == puuid {
				placement = tftInt(participant,"placement")
				for key := range participant { fields["participant."+key] = struct{}{} }
				break
			}
		}
		if placement >= 1 && placement <= 8 { history.ValidPlacements++ } else { history.UnknownPlacements++ }
		id := firstTFTString(object,"gameId","game_id","matchId","match_id")
		match := TFTDiagnosticMatch{
			MatchRef:hashedTFTMatchRef(id,salt), Placement:placement,
			GameStartMS:firstTFTTimestamp(object,"game_datetime","gameCreation","game_creation","game_start_ms"),
			DurationMS:firstTFTDuration(object,"game_length","gameLength","game_length_ms"),
			QueueID:firstTFTString(object,"queueId","queue_id"),
			GameVersion:firstTFTString(object,"game_version","gameVersion"),
			GameType:firstTFTString(object,"tft_game_type","tftGameType"),
			SetName:firstTFTString(object,"tft_set_core_name","setCoreName","tftSetCoreName"),
		}
		if len(history.Matches) < tftDiagnosticMatchLimit {
			history.Matches = append(history.Matches, match)
		}
	}
	for key := range fields { history.Fields = append(history.Fields,key) }
	sort.Strings(history.Fields)
	if len(history.Fields)>60 { history.Fields=history.Fields[:60] }
	return history
}

func findTFTGames(value any) []any {
	if object, ok := value.(map[string]any); ok {
		if gamesValue, exists := object["games"]; exists {
			if games, ok := gamesValue.([]any); ok { return games }
			if nested := findTFTGames(gamesValue); len(nested) > 0 { return nested }
		}
		for _, key := range []string{"data","matchHistory","match_history"} {
			if nested, exists := object[key]; exists { if games:=findTFTGames(nested); len(games)>0 { return games } }
		}
	}
	return nil
}

func firstTFTString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			switch v:=value.(type) {
			case string: if v!="" { return v }
			case float64: return strconv.FormatInt(int64(v),10)
			case json.Number: return v.String()
			}
		}
	}
	return ""
}

func firstTFTTimestamp(object map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			var number int64
			switch v:=value.(type) {
			case float64: number=int64(v)
			case json.Number: number,_=v.Int64()
			case string: number,_=strconv.ParseInt(v,10,64)
			}
			if number>0 { if number<100000000000 { number*=1000 }; return number }
		}
	}
	return 0
}

func firstTFTDuration(object map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			var number int64
			switch v:=value.(type) {
			case float64: number=int64(v)
			case json.Number: number,_=v.Int64()
			case string: number,_=strconv.ParseInt(v,10,64)
			}
			if number>0 { if number<1000000 { number*=1000 }; return number }
		}
	}
	return 0
}

func hashedTFTMatchRef(id string, salt []byte) string {
	if id=="" { return "unknown" }
	hash:=sha256.Sum256(append(append([]byte(nil),salt...),[]byte(id)...))
	return "match-"+hex.EncodeToString(hash[:5])
}

func countTFTDuplicateIDs(first, second any) int {
	firstIDs:=make(map[string]struct{})
	for _, game:=range findTFTGames(first) { if id:=extractTFTGameID(game); id!="" { firstIDs[id]=struct{}{} } }
	duplicates:=0
	for _, game:=range findTFTGames(second) { if id:=extractTFTGameID(game); id!="" { if _,ok:=firstIDs[id];ok {duplicates++} } }
	return duplicates
}

func extractTFTGameID(raw any) string {
	game:=raw
	if object,ok:=raw.(map[string]any);ok { if inner,exists:=object["json"];exists {game=inner} }
	object,ok:=game.(map[string]any);if !ok{return ""}
	return firstTFTString(object,"gameId","game_id","matchId","match_id")
}
