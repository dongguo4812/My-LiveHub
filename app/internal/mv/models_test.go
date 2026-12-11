package mv

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExtractMVItemsFromSearchAndListShapes(t *testing.T) {
	raw := `{
		"code": 200,
		"result": {
			"count": 2,
			"mvs": [
				{"id": 101, "name": "First MV", "artistName": "Singer", "artistId": 7, "imgurl16v9": "https://example.com/1.jpg", "duration": 120000, "playCount": 99},
				{"id": 102, "name": "Second MV", "artist": {"id": 8, "name": "Another"}, "cover": "https://example.com/2.jpg", "duration": 90000}
			]
		}
	}`
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var response map[string]any
	if err := decoder.Decode(&response); err != nil { t.Fatal(err) }
	page := ExtractMVPage(response)
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("unexpected page: %#v", page)
	}
	if page.Items[0].ID != "101" || page.Items[0].Artist != "Singer" || page.Items[0].DurationMS != 120000 {
		t.Fatalf("first MV was not parsed correctly: %#v", page.Items[0])
	}
	if page.Items[1].ID != "102" || page.Items[1].Artist != "Another" || page.Items[1].ArtistID != "8" {
		t.Fatalf("second MV was not parsed correctly: %#v", page.Items[1])
	}
}

func TestExtractMVItemsDeduplicatesRepeatedObjects(t *testing.T) {
	response := map[string]any{
		"data": []any{
			map[string]any{"id": "same", "name": "MV", "artistName": "Singer", "duration": float64(1000)},
			map[string]any{"id": "same", "name": "MV", "artistName": "Singer", "duration": float64(1000)},
		},
	}
	items := ExtractMVItems(response)
	if len(items) != 1 {
		t.Fatalf("expected duplicate IDs to be collapsed, got %d", len(items))
	}
}


func TestExtractMVPageKeepsUnknownTotalWhenAPIOmitsIt(t *testing.T) {
	response := map[string]any{
		"result": map[string]any{
			"mvs": []any{
				map[string]any{"id": "101", "name": "First MV", "artistName": "Singer", "duration": float64(120000)},
			},
		},
	}
	page := ExtractMVPage(response)
	if len(page.Items) != 1 {
		t.Fatalf("expected one parsed item, got %d", len(page.Items))
	}
	if page.Total != 0 {
		t.Fatalf("expected unknown API total to remain zero, got %d", page.Total)
	}
}
