package mv

import (
	"encoding/json"
	"strconv"
	"strings"
)

type MVItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist,omitempty"`
	ArtistID   string `json:"artist_id,omitempty"`
	CoverURL   string `json:"cover_url,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	PlayCount  int64  `json:"play_count,omitempty"`
	PublishTime string `json:"publish_time,omitempty"`
}

type MVPage struct {
	Items []MVItem `json:"items"`
	Total int64    `json:"total"`
}

type MVFavoritesSnapshot struct {
	Source   string     `json:"source"`
	LoggedIn bool       `json:"logged_in"`
	Account  *Account   `json:"account,omitempty"`
	Items    []Favorite `json:"items"`
}

func ExtractMVPage(response map[string]any) MVPage {
	items := ExtractMVItems(response)
	total := extractTotal(response)
	if total == 0 {
		total = int64(len(items))
	}
	return MVPage{Items: items, Total: total}
}

func ExtractMVItems(response map[string]any) []MVItem {
	items := make([]MVItem, 0)
	seen := make(map[string]struct{})
	var visit func(any)
	visit = func(value any) {
		switch current := value.(type) {
		case map[string]any:
			if item, ok := parseMVItem(current); ok {
				if _, exists := seen[item.ID]; !exists {
					seen[item.ID] = struct{}{}
					items = append(items, item)
				}
			}
			for _, child := range current {
				visit(child)
			}
		case []any:
			for _, child := range current {
				visit(child)
			}
		}
	}
	visit(response)
	return items
}

func parseMVItem(value map[string]any) (MVItem, bool) {
	id := firstScalar(value, "id", "mvid", "vid")
	title := firstScalar(value, "name", "title")
	if id == "" || title == "" {
		return MVItem{}, false
	}
	artist := firstScalar(value, "artistName", "artist_name")
	artistID := firstScalar(value, "artistId", "artist_id")
	if artistObject, ok := value["artist"].(map[string]any); ok {
		if artist == "" {
			artist = firstScalar(artistObject, "name", "nickname")
		}
		if artistID == "" {
			artistID = firstScalar(artistObject, "id", "artistId")
		}
	}
	if artist == "" {
		if artists, ok := value["artists"].([]any); ok {
			names := make([]string, 0, len(artists))
			for _, raw := range artists {
				if entry, ok := raw.(map[string]any); ok {
					if name := firstScalar(entry, "name", "nickname"); name != "" {
						names = append(names, name)
					}
				}
			}
			artist = strings.Join(names, " / ")
		}
	}
	cover := firstScalar(value, "cover", "coverUrl", "cover_url", "imgurl16v9", "imgurl", "picUrl", "pic_url")
	duration := firstNumber(value, "duration", "durationms", "duration_ms")
	playCount := firstNumber(value, "playCount", "playcount", "play_count")
	publishTime := firstScalar(value, "publishTime", "publish_time", "publishTimeStr")
	if cover == "" && artist == "" && duration == 0 && playCount == 0 {
		return MVItem{}, false
	}
	return MVItem{
		ID: id, Title: title, Artist: artist, ArtistID: artistID,
		CoverURL: cover, DurationMS: duration, PlayCount: playCount, PublishTime: publishTime,
	}, true
}

func firstScalar(value map[string]any, keys ...string) string {
	for _, key := range keys {
		if result := scalarString(value[key]); result != "" {
			return result
		}
	}
	return ""
}

func firstNumber(value map[string]any, keys ...string) int64 {
	for _, key := range keys {
		switch item := value[key].(type) {
		case json.Number:
			if number, err := item.Int64(); err == nil { return number }
			if number, err := item.Float64(); err == nil { return int64(number) }
		case float64:
			return int64(item)
		case int:
			return int64(item)
		case int64:
			return item
		case string:
			if number, err := strconv.ParseInt(strings.TrimSpace(item), 10, 64); err == nil { return number }
		}
	}
	return 0
}

func extractTotal(value map[string]any) int64 {
	if total := firstNumber(value, "count", "total", "size", "totalCount", "total_count"); total > 0 {
		return total
	}
	for _, key := range []string{"result", "data"} {
		if nested, ok := value[key].(map[string]any); ok {
			if total := firstNumber(nested, "count", "total", "size", "totalCount", "total_count"); total > 0 {
				return total
			}
		}
	}
	return 0
}
