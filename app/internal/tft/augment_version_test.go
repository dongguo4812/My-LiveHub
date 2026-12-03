package tft

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func TestNormalizeTFTClientVersion(t *testing.T) {
	const tftClientVersion = "rls-19.1.0.6065719.Set19.tencent.rls-19-1-0_tencent_set19_latest_shipping"
	for input, want := range map[string]string{
		"19.1.0": "19.1.0",
		"19.1.0.6045507": "19.1.0",
		"018.07.00.123": "18.7.0",
		tftClientVersion: tftClientVersion,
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
	if got, err := tftDataDragonVersionFromClientVersion(tftClientVersion); err != nil || got != "19.1.0" {
		t.Errorf("Data Dragon version = %q, %v; want 19.1.0", got, err)
	}
	if got, err := tftSetNumberFromVersion(tftClientVersion); err != nil || got != 19 {
		t.Errorf("TFT Set number = %d, %v; want 19", got, err)
	}
}

func TestResolveLatestTFTDataDragonVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/versions.json" {
			t.Fatalf("unexpected request path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`["16.23.1","16.22.1"]`))
	}))
	defer server.Close()

	got, err := resolveLatestTFTDataDragonVersion(context.Background(), server.Client(), server.URL+"/versions.json")
	if err != nil {
		t.Fatal(err)
	}
	if got != "16.23.1" {
		t.Fatalf("resolved Data Dragon version = %q, want 16.23.1", got)
	}
}

func TestSuccessfulAugmentVersionPersistsAtomically(t *testing.T) {
	service := NewTFTService(config.TFTConfig{}, filepath.Join(t.TempDir(), "tft"))
	want := tftAugmentVersionRecord{
		ClientVersion: "rls-19.1.0.6065719.Set19.tencent.rls-19-1-0_tencent_set19_latest_shipping",
		SetNumber: 19, UpdatedAt: time.Now().UTC(),
	}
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

func TestDownloadTFTUnrealAugmentsCommitsEachSuccessfulItem(t *testing.T) {
	png := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	mux := http.NewServeMux()
	mux.HandleFunc("/data/zh_CN/tft-augments.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": "19.1.0",
			"data": map[string]any{
				"DA_19_A": map[string]any{"id": "DA_19_A", "name": "中文海克斯 A", "description": "中文描述 A", "image": map[string]any{"full": "DA_19_A.png", "group": "tft-augment"}},
				"DA_19_B": map[string]any{"id": "DA_19_B", "name": "中文海克斯 B", "description": "中文描述 B", "image": map[string]any{"full": "DA_19_B.png", "group": "tft-augment"}},
			},
		})
	})
	mux.HandleFunc("/img/tft-augment/DA_19_A.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) })
	mux.HandleFunc("/img/tft-augment/DA_19_B.png", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	cacheRoot := filepath.Join(root, "cache")
	cacheDir := filepath.Join(cacheRoot, "augments", "sets", "set19")
	indexPath := filepath.Join(root, "data", "augments", "sets", "set19", "index.json")
	_, _, _, err := downloadTFTDataDragonAugments(context.Background(), server.Client(), server.URL, "19.1.0", 19, cacheRoot, cacheDir, indexPath)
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
	if index.SetNumber != 19 || index.GameVersion != "19.1.0" || index.AugmentCount != 1 {
		t.Fatalf("unexpected partial index metadata: %+v", index)
	}
	if len(index.Augments) != 1 || index.Augments[0].Name != "中文海克斯 A" || index.Augments[0].Icon == "" {
		t.Fatalf("successful localized augment was not indexed: %+v", index.Augments)
	}
	if _, err := os.Stat(filepath.Join(cacheRoot, filepath.FromSlash(index.Augments[0].Icon))); err != nil {
		t.Fatalf("downloaded icon was not saved: %v", err)
	}
}

func TestDownloadTFTUnrealAugmentsResumesWithoutRedownloadingCompletedItems(t *testing.T) {
	png := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	var firstIconRequests int
	mux := http.NewServeMux()
	mux.HandleFunc("/data/zh_CN/tft-augments.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"19.1.0","data":{"DA_19_A":{"id":"DA_19_A","name":"中文海克斯 A","image":{"full":"DA_19_A.png","group":"tft-augment"}}}}`))
	})
	mux.HandleFunc("/img/tft-augment/DA_19_A.png", func(w http.ResponseWriter, _ *http.Request) {
		firstIconRequests++
		_, _ = w.Write(png)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	cacheRoot := filepath.Join(root, "cache")
	cacheDir := filepath.Join(cacheRoot, "augments", "sets", "set19")
	indexPath := filepath.Join(root, "data", "augments", "sets", "set19", "index.json")
	for i := 0; i < 2; i++ {
		if _, _, _, err := downloadTFTDataDragonAugments(context.Background(), server.Client(), server.URL, "19.1.0", 19, cacheRoot, cacheDir, indexPath); err != nil {
			t.Fatal(err)
		}
	}
	if firstIconRequests != 1 {
		t.Fatalf("completed icon downloaded %d times, want once", firstIconRequests)
	}
}

func TestDownloadTFTUnrealAugmentsRejectsVersionMismatch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/data/zh_CN/tft-augments.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"19.2.0","data":{"DA_19_A":{"id":"DA_19_A","name":"中文名称","image":{"full":"A.png","group":"tft-augment"}}}}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	_, _, _, err := downloadTFTDataDragonAugments(context.Background(), server.Client(), server.URL, "19.1.0", 19, t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "index.json"))
	if err == nil {
		t.Fatal("version mismatch should not be accepted")
	}
}
