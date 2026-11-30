package tft

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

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

func parseTFTRankedQueues(value any) []TFTRankedQueue {
	byType := make(map[string]TFTRankedQueue)
	appendQueue := func(queueType, source string, raw any) {
		item, ok := raw.(map[string]any)
		if !ok || !strings.HasPrefix(queueType, "RANKED_TFT") { return }
		candidate := TFTRankedQueue{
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
	queues := make([]TFTRankedQueue, 0, len(byType))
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
