package tft

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

const testTFTClientVersion19 = "rls-19.1.0.6065719.Set19.tencent.rls-19-1-0_tencent_set19_latest_shipping"

func TestNormalizeTFTClientVersion(t *testing.T) {
	for input, want := range map[string]string{
		"19.1.0": "19.1.0",
		"19.1.0.6045507": "19.1.0",
		"018.07.00.123": "18.7.0",
		testTFTClientVersion19: testTFTClientVersion19,
	} {
		got, err := normalizeTFTClientVersion(input)
		if err != nil || got != want {
			t.Errorf("normalizeTFTClientVersion(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", "19.1", "x.1.0", "19.-1.0", "rls-19.1.0.6065719", "rls-x.1.0.6065719.Set19.tencent"} {
		if _, err := normalizeTFTClientVersion(input); err == nil {
			t.Errorf("normalizeTFTClientVersion(%q) should fail", input)
		}
	}
	if got, err := tftSetNumberFromVersion(testTFTClientVersion19); err != nil || got != 19 {
		t.Errorf("TFT Set number = %d, %v; want 19", got, err)
	}
}

func TestSuccessfulAugmentVersionPersistsAtomically(t *testing.T) {
	service := NewTFTService(config.TFTConfig{}, filepath.Join(t.TempDir(), "tft"))
	want := tftAugmentVersionRecord{ClientVersion: testTFTClientVersion19, SetNumber: 19, UpdatedAt: time.Now().UTC()}
	if err := service.writeSuccessfulAugmentVersion(want); err != nil {
		t.Fatal(err)
	}
	got, err := service.readSuccessfulAugmentVersion()
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientVersion != want.ClientVersion || got.SetNumber != want.SetNumber || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("read version record = %+v, want %+v", got, want)
	}
}

func metaTFTLookupJSON(setNumber int, augments ...map[string]any) []byte {
	body := map[string]any{
		"_metadata": map[string]any{"set": fmt.Sprintf("TFTSet%d", setNumber), "setName": fmt.Sprintf("Test Set %d", setNumber), "coreHash": "test-core-hash"},
		"augments": augments,
	}
	encoded, _ := json.Marshal(body)
	return encoded
}

func TestDownloadMetaTFTAugmentsCommitsEachSuccessfulItem(t *testing.T) {
	png := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	mux := http.NewServeMux()
	mux.HandleFunc("/lookups/TFTSet19_latest_zh_cn.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(metaTFTLookupJSON(19,
			map[string]any{"apiName": "DA_19_A", "name": "中文海克斯 A", "desc": "中文描述 A", "icon": "T_AugmentIcon_AdvancedLoan", "rarity": "Gold", "type": "regular"},
			map[string]any{"apiName": "DA_19_B", "name": "中文海克斯 B", "desc": "中文描述 B", "icon": "T_AugmentIcon_Ascension", "rarity": "Silver", "type": "regular"},
		))
	})
	mux.HandleFunc("/file/metatft/augments/da_19_a.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) })
	mux.HandleFunc("/file/metatft/augments/da_19_b.png", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	cacheRoot := filepath.Join(root, "cache")
	cacheDir := filepath.Join(cacheRoot, "augments", "sets", "set19")
	indexPath := filepath.Join(root, "data", "augments", "sets", "set19", "index.json")
	_, _, _, err := downloadTFTMetaTFTAugments(context.Background(), server.Client(), server.URL, server.URL, testTFTClientVersion19, 19, cacheRoot, cacheDir, indexPath)
	if err == nil {
		t.Fatal("second icon failure should leave the update incomplete")
	}
	raw, readErr := os.ReadFile(indexPath)
	if readErr != nil {
		t.Fatalf("successful first item was not committed to index: %v", readErr)
	}
	var index TFTAugmentIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		t.Fatal(err)
	}
	if index.SetNumber != 19 || index.GameVersion != testTFTClientVersion19 || index.AugmentCount != 1 {
		t.Fatalf("unexpected partial index metadata: %+v", index)
	}
	if len(index.Augments) != 1 || index.Augments[0].Name != "中文海克斯 A" || index.Augments[0].Description != "中文描述 A" || index.Augments[0].Icon == "" {
		t.Fatalf("successful localized augment was not indexed: %+v", index.Augments)
	}
	if index.SetNames[0] != "Test Set 19" || index.Augments[0].SourceIcon != "T_AugmentIcon_AdvancedLoan" || index.Augments[0].Type != "regular" {
		t.Fatalf("source metadata was not preserved: %+v", index)
	}
	if index.Augments[0].Level != "kGold" {
		t.Fatalf("augment rarity was not mapped: %+v", index.Augments[0])
	}
	if _, err := os.Stat(filepath.Join(cacheRoot, filepath.FromSlash(index.Augments[0].Icon))); err != nil {
		t.Fatalf("downloaded icon was not saved: %v", err)
	}
}

func TestDownloadMetaTFTAugmentsResumesWithoutRedownloadingCompletedItems(t *testing.T) {
	png := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	var iconRequests int
	mux := http.NewServeMux()
	mux.HandleFunc("/lookups/TFTSet19_latest_zh_cn.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(metaTFTLookupJSON(19, map[string]any{"apiName": "DA_19_A", "name": "中文海克斯 A", "desc": "描述", "icon": "T_AugmentIcon_AdvancedLoan", "rarity": "Gold", "type": "regular"}))
	})
	mux.HandleFunc("/file/metatft/augments/da_19_a.png", func(w http.ResponseWriter, _ *http.Request) {
		iconRequests++
		_, _ = w.Write(png)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	cacheRoot := filepath.Join(root, "cache")
	cacheDir := filepath.Join(cacheRoot, "augments", "sets", "set19")
	indexPath := filepath.Join(root, "data", "augments", "sets", "set19", "index.json")
	for i := 0; i < 2; i++ {
		if _, _, _, err := downloadTFTMetaTFTAugments(context.Background(), server.Client(), server.URL, server.URL, testTFTClientVersion19, 19, cacheRoot, cacheDir, indexPath); err != nil {
			t.Fatal(err)
		}
	}
	if iconRequests != 1 {
		t.Fatalf("completed icon downloaded %d times, want once", iconRequests)
	}
}


func TestParseTFTSet18JSONFixture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "TFTSet18_latest_zh_cn.json"))
	if err != nil {
		t.Fatalf("read uploaded Set 18 JSON fixture: %v", err)
	}
	var payload tftMetaTFTLookupPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("parse uploaded Set 18 JSON fixture: %v", err)
	}
	if payload.Metadata.Set != "TFTSet18" || payload.Metadata.SetName != "Enchanted Wilds" {
		t.Fatalf("unexpected Set metadata: %+v", payload.Metadata)
	}
	if len(payload.Augments) != 261 {
		t.Fatalf("parsed %d augments, want 261 from the uploaded fixture", len(payload.Augments))
	}
	levels := map[string]int{}
	for _, augment := range payload.Augments {
		if augment.APIName == "" || augment.Name == "" || augment.Description == "" || augment.Icon == "" || augment.Type == "" {
			t.Fatalf("augment is missing a source field: %+v", augment)
		}
		level := normalizeTFTAugmentLevel(augment.Rarity)
		if level == "" {
			t.Fatalf("unrecognized rarity %s for %s", augment.Rarity, augment.APIName)
		}
		levels[level]++
	}
	if levels["kGold"] != 116 || levels["kSilver"] != 72 || levels["kPrismatic"] != 73 {
		t.Fatalf("unexpected rarity distribution: %+v", levels)
	}
}

func TestDownloadMetaTFTAugmentsRejectsSetMismatch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/lookups/TFTSet19_latest_zh_cn.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(metaTFTLookupJSON(18, map[string]any{"apiName": "DA_18_A", "name": "错误赛季"}))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	_, _, _, err := downloadTFTMetaTFTAugments(context.Background(), server.Client(), server.URL, server.URL, testTFTClientVersion19, 19, t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "index.json"))
	if err == nil {
		t.Fatal("Set mismatch should not be accepted")
	}
}


func TestDownloadMetaTFTAugmentsDeduplicatesByChineseName(t *testing.T) {
	png := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	mux := http.NewServeMux()
	mux.HandleFunc("/lookups/TFTSet19_latest_zh_cn.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(metaTFTLookupJSON(19,
			map[string]any{"apiName":"DA_SHARED","name":"重复名称","desc":"首次记录","icon":"T_Icon_A","rarity":"Silver","type":"regular"},
			map[string]any{"apiName":"DA_OTHER","name":"重复名称","desc":"后续记录不加入","icon":"T_Icon_B","rarity":"Gold","type":"regular"},
			map[string]any{"apiName":"DA_SHARED","name":"不同名称","desc":"apiName 可重复","icon":"T_Icon_A","rarity":"Gold","type":"regular"},
		))
	})
	mux.HandleFunc("/file/metatft/augments/da_shared.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) })
	mux.HandleFunc("/file/metatft/augments/da_other.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) })
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	cacheRoot := filepath.Join(root, "cache")
	cacheDir := filepath.Join(cacheRoot, "augments", "sets", "set19")
	indexPath := filepath.Join(root, "data", "augments", "sets", "set19", "index.json")
	index, _, _, err := downloadTFTMetaTFTAugments(context.Background(), server.Client(), server.URL, server.URL, testTFTClientVersion19, 19, cacheRoot, cacheDir, indexPath)
	if err != nil { t.Fatal(err) }
	if index.AugmentCount != 2 || len(index.Augments) != 2 {
		t.Fatalf("expected 2 unique Chinese names, got count=%d records=%d", index.AugmentCount, len(index.Augments))
	}
	byName := make(map[string]TFTAugmentRecord, len(index.Augments))
	for _, item := range index.Augments { byName[item.Name] = item }
	if got := byName["重复名称"]; got.APIName != "DA_SHARED" || got.Description != "首次记录" || got.Level != "kSilver" {
		t.Fatalf("same-name record should keep the first occurrence: %+v", got)
	}
	if got := byName["不同名称"]; got.APIName != "DA_SHARED" || got.Description != "apiName 可重复" {
		t.Fatalf("different Chinese names sharing an apiName must both be retained: %+v", got)
	}
}

func TestSet19FixtureContainsOnlyExpectedDuplicateChineseNames(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "TFTSet19_latest_zh_cn.json"))
	if err != nil { t.Fatalf("read uploaded Set 19 JSON fixture: %v", err) }
	var payload tftMetaTFTLookupPayload
	if err := json.Unmarshal(raw, &payload); err != nil { t.Fatalf("parse Set 19 fixture: %v", err) }
	if payload.Metadata.Set != "TFTSet19" || len(payload.Augments) != 372 {
		t.Fatalf("unexpected Set 19 fixture metadata/count: set=%q augments=%d", payload.Metadata.Set, len(payload.Augments))
	}
	counts := make(map[string]int)
	for _, augment := range payload.Augments { counts[strings.TrimSpace(augment.Name)]++ }
	duplicates := make(map[string]int)
	uniqueNameCount := len(counts)
	for name, count := range counts {
		if name == "" { t.Fatal("Set 19 contains an empty Chinese name") }
		if count > 1 { duplicates[name] = count } else { uniqueNames++ }
	}
	if uniqueNameCount != 369 || len(duplicates) != 2 || duplicates["盲盒"] != 3 || duplicates["盲盒 II"] != 2 {
		t.Fatalf("unexpected duplicate-name distribution: unique=%d duplicates=%v", uniqueNameCount, duplicates)
	}
}
