package tft

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/lcu"
)

func TestExtractTFTCredentialsUsesLeagueRemotingToken(t *testing.T) {
	credentials, ok := lcu.ExtractCredentials(`"LeagueClientUx.exe" --riotclient-auth-token=wrong --remoting-auth-token=real_token-123 --app-port=54321`)
	if !ok {
		t.Fatal("expected LCU credentials to be extracted")
	}
	if credentials.Port != 54321 || credentials.Token != "real_token-123" {
		t.Fatalf("unexpected credentials: port=%d token=%q", credentials.Port, credentials.Token)
	}
}

func TestExtractTFTCredentialsRejectsRiotClientTokenOnly(t *testing.T) {
	if _, ok := lcu.ExtractCredentials(`RiotClientServices.exe --riotclient-auth-token=not-lcu --app-port=1234`); ok {
		t.Fatal("Riot Client token must not be accepted as LCU credentials")
	}
}

func TestValidateTFTRankedQueueDiagnostics(t *testing.T) {
	complete := []TFTDiagnosticQueue{
		{QueueType: "RANKED_TFT", Tier: "GOLD", Fields: []string{"tier", "leaguePoints"}},
		{QueueType: "RANKED_TFT_DOUBLE_UP", Tier: "SILVER", Fields: []string{"tier", "leaguePoints"}},
	}
	if status, _ := validateTFTRankedQueueDiagnostics(complete); status != "success" {
		t.Fatalf("complete queues status = %q, want success", status)
	}
	if status, message := validateTFTRankedQueueDiagnostics(complete[:1]); status != "warning" || !strings.Contains(message, "RANKED_TFT_DOUBLE_UP") {
		t.Fatalf("missing double-up queue = (%q, %q), want warning mentioning double-up", status, message)
	}
	incomplete := append([]TFTDiagnosticQueue(nil), complete...)
	incomplete[1].Fields = []string{"tier"}
	if status, message := validateTFTRankedQueueDiagnostics(incomplete); status != "warning" || !strings.Contains(message, "RANKED_TFT_DOUBLE_UP") {
		t.Fatalf("incomplete double-up fields = (%q, %q), want warning", status, message)
	}
	emptyDoubleUp := []TFTDiagnosticQueue{
		{QueueType: "RANKED_TFT", Tier: "IRON", Fields: []string{"tier", "leaguePoints"}},
		{QueueType: "RANKED_TFT_DOUBLE_UP", DivisionRawType: "string", DivisionRawValue: "NA", Fields: []string{"wins", "losses"}},
	}
	if status, message := validateTFTRankedQueueDiagnostics(emptyDoubleUp); status != "success" || !strings.Contains(message, "未验证") {
		t.Fatalf("empty double-up placeholder must not invalidate verified solo rank = (%q, %q)", status, message)
	}
}

func TestParseTFTRankedQueuesSupportsQueueMapAndQueues(t *testing.T) {
	value := map[string]any{
		"queueMap": map[string]any{
			"RANKED_TFT": map[string]any{"tier":"DIAMOND","division":"II","leaguePoints":77.0,"wins":12.0,"losses":8.0},
		},
		"queues": []any{
			map[string]any{"queueType":"RANKED_TFT","tier":"DIAMOND","division":"II","leaguePoints":77.0,"wins":12.0,"losses":8.0},
			map[string]any{"queueType":"RANKED_TFT_TURBO","tier":"BLUE","division":"I","leaguePoints":30.0},
		},
	}
	queues := parseTFTRankedQueues(value)
	if len(queues) != 2 {
		t.Fatalf("expected two unique TFT queues, got %d", len(queues))
	}
	if len(queues[0].Sources) != 2 || !containsString(queues[0].Sources, "queueMap") || !containsString(queues[0].Sources, "queues") {
		t.Fatalf("expected duplicate queue sources to be merged: %#v", queues[0])
	}
	if queues[0].QueueType != "RANKED_TFT" || queues[0].Tier != "DIAMOND" || queues[0].LeaguePoints != 77 {
		t.Fatalf("unexpected standard queue: %#v", queues[0])
	}
	if queues[1].QueueType != "RANKED_TFT_TURBO" {
		t.Fatalf("unexpected turbo queue: %#v", queues[1])
	}
}

func TestSummarizeTFTMatchesRedactsIdentifiers(t *testing.T) {
	const puuid = "sensitive-puuid-value"
	value := map[string]any{
		"active_puuid": puuid,
		"games": []any{
			map[string]any{
				"json": map[string]any{
					"gameId": "CN_987654321",
					"gameCreation": float64(1790000000000),
					"game_length": float64(1800),
					"game_version": "16.1",
					"queueId": float64(1100),
					"tft_set_core_name": "TFTSet16",
					"participants": []any{
						map[string]any{"puuid":puuid,"placement":float64(2)},
					},
				},
			},
		},
	}
	salt := []byte("random-per-run-salt")
	history := summarizeTFTMatches(value, puuid, salt)
	if history.RecordCount != 1 || history.ValidPlacements != 1 || history.Matches[0].Placement != 2 {
		t.Fatalf("unexpected history summary: %#v", history)
	}
	if history.Matches[0].GameStartMS != 1790000000000 || history.Matches[0].DurationMS != 1800000 {
		t.Fatalf("unexpected time normalization: %#v", history.Matches[0])
	}
	if history.Matches[0].MatchRef == "CN_987654321" || !strings.HasPrefix(history.Matches[0].MatchRef, "match-") {
		t.Fatalf("match id was not anonymized: %q", history.Matches[0].MatchRef)
	}
	encoded, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), puuid) || strings.Contains(string(encoded), "CN_987654321") {
		t.Fatalf("sensitive identifier leaked into exported history: %s", encoded)
	}
}

func TestCountTFTDuplicateIDsAcrossPages(t *testing.T) {
	first := map[string]any{"games":[]any{
		map[string]any{"json":map[string]any{"gameId":"a"}},
		map[string]any{"json":map[string]any{"gameId":"b"}},
	}}
	second := map[string]any{"games":[]any{
		map[string]any{"json":map[string]any{"gameId":"b"}},
		map[string]any{"json":map[string]any{"gameId":"c"}},
	}}
	if got := countTFTDuplicateIDs(first, second); got != 1 {
		t.Fatalf("expected one duplicate id, got %d", got)
	}
}


func TestParseTFTRankedQueuesMergesMissingFields(t *testing.T) {
	value := map[string]any{
		"queueMap": map[string]any{"RANKED_TFT": map[string]any{"division":"I"}},
		"queues": []any{map[string]any{"queueType":"RANKED_TFT","tier":"DIAMOND","leaguePoints":42.0}},
	}
	queues := parseTFTRankedQueues(value)
	if len(queues) != 1 || queues[0].Tier != "DIAMOND" || queues[0].Division != "I" || queues[0].LeaguePoints != 42 {
		t.Fatalf("expected merged standard queue: %#v", queues)
	}
}

func TestCompareTFTMatchHistoriesIncludesSecondPage(t *testing.T) {
	lcu := TFTDiagnosticHistory{Available:true, Matches:[]TFTDiagnosticMatch{{MatchRef:"match-1",Placement:1}}}
	sgp := TFTDiagnosticHistory{Available:true, Matches:[]TFTDiagnosticMatch{{MatchRef:"match-1",Placement:1}}, NextPageMatches:[]TFTDiagnosticMatch{{MatchRef:"match-2",Placement:2}}}
	result := compareTFTMatchHistories(lcu, sgp)
	if result.Matched != 1 || result.SGPOnly != 1 || result.LCUOnly != 0 {
		t.Fatalf("second page was not included in comparison: %#v", result)
	}
}

func TestValidTFTSGPBaseRequiresHTTPS(t *testing.T) {
	if !validTFTSGPBase("https://sgp.example.qq.com/") {
		t.Fatal("expected HTTPS SGP route to be accepted")
	}
	for _, raw := range []string{"http://sgp.example.invalid", "https://user:pass@sgp.example.qq.com", "https://sgp.example.invalid", "http://sgp.example.qq.com", "not-a-url"} {
		if validTFTSGPBase(raw) {
			t.Fatalf("expected invalid SGP route to be rejected: %q", raw)
		}
	}
}

func TestCompareTFTMatchHistories(t *testing.T) {
	lcu := TFTDiagnosticHistory{Available:true, Matches:[]TFTDiagnosticMatch{
		{MatchRef:"match-a",Placement:1,GameStartMS:100000},
		{MatchRef:"match-b",Placement:4,GameStartMS:200000},
	}}
	sgp := TFTDiagnosticHistory{Available:true, Matches:[]TFTDiagnosticMatch{
		{MatchRef:"match-a",Placement:2,GameStartMS:100000},
	}, NextPageMatches:[]TFTDiagnosticMatch{
		{MatchRef:"match-c",Placement:3,GameStartMS:300000},
	}}
	result := compareTFTMatchHistories(lcu,sgp)
	if !result.Compared || result.Matched != 1 || result.LCUOnly != 1 || result.SGPOnly != 1 || result.PlacementMismatch != 1 {
		t.Fatalf("unexpected cross-source comparison: %#v",result)
	}
}


func TestTFTPaginationStageAcceptsSuccessfulMessageWithDetails(t *testing.T) {
	status, _ := tftPaginationStage(TFTDiagnosticHistory{
		RecordCount: 20, PaginationChecked: true, PaginationSucceeded: true,
		PaginationMessage: "已成功读取第二页；两页共 40 条，跨页重复 0 条",
	})
	if status != "success" { t.Fatalf("successful second page should pass, got %q", status) }
}

func TestTFTPaginationStageWarnsWhenSecondPageFailed(t *testing.T) {
	status, _ := tftPaginationStage(TFTDiagnosticHistory{
		RecordCount: 20, PaginationChecked: true, PaginationSucceeded: false,
		PaginationMessage: "第二页请求超时",
	})
	if status != "warning" { t.Fatalf("failed second page should warn, got %q", status) }
}

func TestInspectTFTQueueMetadataReadsCatalogWithoutHistoryMatches(t *testing.T) {
	catalogBody := []byte("[{\"id\":1090,\"name\":\"云顶之弈（自然之力 匹配 BETA测试）\",\"description\":\"自然之力 匹配(BETA)\",\"queueType\":\"NORMAL_TFT\",\"gameMode\":\"TFT\",\"queueAvailability\":\"Available\"},{\"id\":1100,\"name\":\"自然之力排位\",\"description\":\"自然之力排位\",\"queueType\":\"RANKED_TFT\",\"gameMode\":\"TFT\",\"queueAvailability\":\"Available\"},{\"id\":1160,\"name\":\"双人作战\",\"description\":\"双人作战\",\"queueType\":\"RANKED_TFT_DOUBLE_UP\",\"gameMode\":\"TFT\",\"queueAvailability\":\"Available\"},{\"id\":9999,\"name\":\"恭喜发财\",\"description\":\"特殊玩法\",\"queueType\":\"NORMAL_TFT\",\"gameMode\":\"TFT\"}]")
	request := func(path string) (tftHTTPResult, error) {
		if path != "/lol-game-queues/v1/queues" {
			t.Fatalf("unexpected request path: %s", path)
		}
		return tftHTTPResult{Status: 200, Body: catalogBody}, nil
	}
	items, catalog := inspectTFTQueueMetadata(request)
	if catalog.Status != "available" || catalog.HTTPStatus != 200 { t.Fatalf("catalog status not preserved: %#v", catalog) }
	if len(items) != 3 {
		t.Fatalf("catalog should return only the three exact supported queues, got %#v", items)
	}
	modes := map[string]string{}
	for _, item := range items {
		modes[item.QueueID] = item.Mode
	}
	if modes["1090"] != TFTQueueModeSolo || modes["1100"] != TFTQueueModeSolo || modes["1160"] != TFTQueueModeDoubleUp {
		t.Fatalf("unexpected supported queue classification: %#v", modes)
	}
}

func TestInspectTFTQueueMetadataFallsBackToHistoryQueueIDs(t *testing.T) {
	calls := 0
	request := func(path string) (tftHTTPResult, error) {
		calls++
		if path == "/lol-game-queues/v1/queues" {
			return tftHTTPResult{Status: 200, Body: []byte("[]")}, nil
		}
		if path != "/lol-game-queues/v1/queues/1100" {
			t.Fatalf("unexpected queue path: %s", path)
		}
		return tftHTTPResult{Status: 200, Body: []byte("{\"name\":\"Ranked TFT\",\"queueType\":\"RANKED_TFT\",\"gameMode\":\"TFT\"}")}, nil
	}
	items, catalog := inspectTFTQueueMetadata(request,
		TFTDiagnosticHistory{Matches: []TFTDiagnosticMatch{{QueueID: "1100"}, {QueueID: "1100"}}},
		TFTDiagnosticHistory{NextPageMatches: []TFTDiagnosticMatch{{QueueID: "1100"}}},
	)
	if catalog.Status != "available" { t.Fatalf("catalog should be available: %#v", catalog) }
	if calls != 2 || len(items) != 1 || items[0].Status != "available" || items[0].QueueType != "RANKED_TFT" {
		t.Fatalf("history fallback should deduplicate and parse metadata: calls=%d items=%#v", calls, items)
	}
}


func TestParseTFTRankedQueuesIgnoresEmptyRankFields(t *testing.T) {
	value := map[string]any{
		"queueMap": map[string]any{
			"RANKED_TFT": map[string]any{"tier": "", "division": "NA", "leaguePoints": nil},
			"RANKED_TFT_DOUBLE_UP": map[string]any{"tier": nil, "leaguePoints": "not-a-number"},
		},
	}
	queues := parseTFTRankedQueues(value)
	if len(queues) != 2 {
		t.Fatalf("expected both ranked queue records, got %#v", queues)
	}
	for _, queue := range queues {
		if containsString(queue.Fields, "tier") || containsString(queue.Fields, "leaguePoints") {
			t.Fatalf("empty values must not be reported as usable fields: %#v", queue)
		}
	}
	if status, _ := validateTFTRankedQueueDiagnostics(queues); status != "warning" {
		t.Fatalf("empty ranked values must keep diagnostic warning, got %q", status)
	}
}

func TestParseTFTRankedQueuesAcceptsZeroLeaguePoints(t *testing.T) {
	value := map[string]any{
		"queueMap": map[string]any{
			"RANKED_TFT": map[string]any{"tier": "GOLD", "leaguePoints": float64(0)},
			"RANKED_TFT_DOUBLE_UP": map[string]any{"tier": "SILVER", "leaguePoints": "0"},
		},
	}
	queues := parseTFTRankedQueues(value)
	if len(queues) != 2 {
		t.Fatalf("expected both ranked queue records, got %#v", queues)
	}
	for _, queue := range queues {
		if !containsString(queue.Fields, "tier") || !containsString(queue.Fields, "leaguePoints") {
			t.Fatalf("zero LP is a valid numeric value: %#v", queue)
		}
	}
	if status, _ := validateTFTRankedQueueDiagnostics(queues); status != "success" {
		t.Fatalf("valid tier and zero LP should pass field validation, got %q", status)
	}
}


func TestValidateTFTRankedQueueDiagnosticsReportsBothFailures(t *testing.T) {
	queues := []TFTDiagnosticQueue{
		{QueueType: "RANKED_TFT", Tier: "IRON", Fields: []string{"tier"}},
		{QueueType: "RANKED_TFT_DOUBLE_UP", Tier: "BRONZE", Fields: []string{"tier"}},
	}
	status, message := validateTFTRankedQueueDiagnostics(queues)
	if status != "warning" || !strings.Contains(message, "RANKED_TFT") || !strings.Contains(message, "RANKED_TFT_DOUBLE_UP") {
		t.Fatalf("expected both partially populated ranked queues in warning, got (%q, %q)", status, message)
	}
}


func TestParseTFTRankedQueuesPreservesRawDivisionEvidence(t *testing.T) {
	queues := parseTFTRankedQueues(map[string]any{
		"queueMap": map[string]any{
			"RANKED_TFT": map[string]any{"tier": "", "division": "NA"},
			"RANKED_TFT_DOUBLE_UP": map[string]any{"division": float64(4)},
		},
	})
	if len(queues) != 2 {
		t.Fatalf("expected both ranked queue records, got %#v", queues)
	}
	if queues[0].DivisionRawType != "string" || queues[0].DivisionRawValue != "NA" {
		t.Fatalf("expected raw string NA evidence, got %#v", queues[0])
	}
	if queues[1].DivisionRawType != "float64" || queues[1].DivisionRawValue != "" {
		t.Fatalf("expected numeric type without exporting numeric division, got %#v", queues[1])
	}
}


func TestTFTQueueMetadataStageRequiresAllThreeAvailableCNQueues(t *testing.T) {
	items := []TFTDiagnosticQueueMetadata{
		{QueueID: "1090", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "云顶之弈（自然之力 匹配 BETA测试）", Description: "自然之力 匹配(BETA)", GameMode: "TFT", QueueAvailability: "Available", Mode: TFTQueueModeSolo},
		{QueueID: "1100", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "自然之力排位", GameMode: "TFT", QueueAvailability: "Available", Mode: TFTQueueModeSolo},
		{QueueID: "1160", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "双人作战", GameMode: "TFT", QueueAvailability: "Available", Mode: TFTQueueModeDoubleUp},
	}
	status, _, httpStatus := tftQueueMetadataStage(items, TFTDiagnosticQueueCatalog{Status:"available",HTTPStatus:200})
	if status != "success" || httpStatus != 200 {
		t.Fatalf("complete available catalog should pass, got status=%q HTTP=%d", status, httpStatus)
	}
	status, message, _ := tftQueueMetadataStage(items[:2], TFTDiagnosticQueueCatalog{Status:"available",HTTPStatus:200})
	if status != "warning" || !strings.Contains(message, "双人作战") {
		t.Fatalf("missing double-up must warn, got (%q, %q)", status, message)
	}
}

func TestTFTQueueMetadataStageRejectsUnavailableOrUnconfirmedEntries(t *testing.T) {
	items := []TFTDiagnosticQueueMetadata{
		{QueueID: "1090", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "自然之力匹配（BETA）", GameMode: "TFT", QueueAvailability: "Available", Mode: TFTQueueModeSolo},
		{QueueID: "1100", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "自然之力排位", GameMode: "TFT", QueueAvailability: "Unavailable", Mode: TFTQueueModeSolo},
		{QueueID: "1160", Source: "catalog", Status: "available", HTTPStatus: 200, Name: "双人作战", GameMode: "TFT", QueueAvailability: "Available", Mode: TFTQueueModeDoubleUp},
	}
	status, message, _ := tftQueueMetadataStage(items, TFTDiagnosticQueueCatalog{Status:"available",HTTPStatus:200})
	if status != "warning" || !strings.Contains(message, "自然之力排位") {
		t.Fatalf("unavailable ranked queue must warn, got (%q, %q)", status, message)
	}
}

func TestInspectTFTQueueMetadataReportsCatalogFailure(t *testing.T) {
	request := func(path string) (tftHTTPResult, error) {
		if path == "/lol-game-queues/v1/queues" { return tftHTTPResult{Status: 503}, tftHTTPStatusError{status: 503} }
		return tftHTTPResult{Status: 404}, tftHTTPStatusError{status: 404}
	}
	items, catalog := inspectTFTQueueMetadata(request)
	status, message, httpStatus := tftQueueMetadataStage(items, catalog)
	if status != "warning" || httpStatus != 503 || !strings.Contains(message, "HTTP 503") {
		t.Fatalf("catalog failure should be explicit, got items=%#v catalog=%#v status=%q HTTP=%d message=%q", items, catalog, status, httpStatus, message)
	}
}


func TestParseTFTRankedQueuesDoesNotExposeNADivision(t *testing.T) {
	queues := parseTFTRankedQueues(map[string]any{"queueMap": map[string]any{"RANKED_TFT": map[string]any{"tier":"GOLD","division":"NA","leaguePoints":10.0}}})
	if len(queues) != 1 { t.Fatalf("expected one ranked queue, got %#v", queues) }
	if queues[0].Division != "" || containsString(queues[0].Fields, "division") { t.Fatalf("NA must not render as a division: %#v", queues[0]) }
	if queues[0].DivisionRawValue != "NA" || queues[0].DivisionRawType != "string" { t.Fatalf("raw division evidence was lost: %#v", queues[0]) }
}

func TestParseTFTRankedQueuesKeepsValidRomanDivision(t *testing.T) {
	queues := parseTFTRankedQueues(map[string]any{"queueMap": map[string]any{"RANKED_TFT": map[string]any{"tier":"GOLD","division":"III","leaguePoints":10.0}}})
	if len(queues) != 1 || queues[0].Division != "III" || !containsString(queues[0].Fields, "division") { t.Fatalf("valid division should be retained: %#v", queues) }
}


func TestTFTSafeDiagnosticLabelAcceptsCNRegionAndLocale(t *testing.T) {
	if got := tftSafeDiagnosticLabel("TENCENT"); got != "TENCENT" { t.Fatalf("region label changed: %q", got) }
	if got := tftSafeDiagnosticLabel("zh_CN"); got != "zh_CN" { t.Fatalf("locale label changed: %q", got) }
	for _, raw := range []string{"CN/NA", "https://example.com", "TENCENT\\n"} {
		if got := tftSafeDiagnosticLabel(raw); got != "" { t.Fatalf("unsafe region label %q was retained as %q", raw, got) }
	}
}


func TestTFTQueueMetadataFromResponsePreservesHTTPStatus(t *testing.T) {
	item := tftQueueMetadataFromResponse("1100", tftHTTPResult{
		Status: 200,
		Body: []byte("{\"name\":\"自然之力排位\",\"gameMode\":\"TFT\",\"queueAvailability\":\"Available\"}"),
	})
	if item.Status != "available" || item.HTTPStatus != 200 || item.QueueAvailability != "Available" {
		t.Fatalf("queue metadata response evidence was not preserved: %#v", item)
	}
}

func TestTFTDecodeStringAcceptsLCUStringResponses(t *testing.T) {
	for _, raw := range []string{`"session-token-value"`, "session-token-value", `{"token":"session-token-value"}`} {
		if got := tftDecodeString([]byte(raw)); got != "session-token-value" {
			t.Fatalf("tftDecodeString(%q) = %q", raw, got)
		}
	}
}

func TestTFTDecodeStringAcceptsLeagueEdgeURL(t *testing.T) {
	const endpoint = "https://hn1-k8s-sgp.lol.qq.com:21019"
	got := tftDecodeString([]byte(`"https://hn1-k8s-sgp.lol.qq.com:21019"`))
	if got != endpoint || !validTFTSGPBase(got) {
		t.Fatalf("unexpected League Edge URL: %q", got)
	}
}

func TestTFTQueueMetadataStageDoesNotTreatHistoryFallbackAsCatalogCoverage(t *testing.T) {
 items:=[]TFTDiagnosticQueueMetadata{
  {QueueID:"1090",Source:"catalog",Status:"available",HTTPStatus:200,Name:"云顶之弈（自然之力 匹配 BETA测试）",Description:"自然之力 匹配(BETA)",GameMode:"TFT",QueueAvailability:"Available",Mode:TFTQueueModeSolo},
  {QueueID:"1100",Source:"history",Status:"available",HTTPStatus:200,Name:"自然之力排位",GameMode:"TFT",QueueAvailability:"Available",Mode:TFTQueueModeSolo},
  {QueueID:"1160",Source:"history",Status:"available",HTTPStatus:200,Name:"双人作战",GameMode:"TFT",QueueAvailability:"Available",Mode:TFTQueueModeDoubleUp},
 }
 status,message,_:=tftQueueMetadataStage(items,TFTDiagnosticQueueCatalog{Status:"available",HTTPStatus:200})
 if status!="warning"||!strings.Contains(message,"自然之力排位")||!strings.Contains(message,"双人作战"){t.Fatalf("historical queue lookups must not fake complete catalog coverage: (%q,%q)",status,message)}
}
