package tft

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func TestUniqueTFTStrings(t *testing.T) {
	got := uniqueTFTStrings([]string{"名称", "别名", "名称", "", "  别名  "})
	if len(got) != 2 || got[0] != "名称" || got[1] != "别名" {
		t.Fatalf("unexpected aliases: %#v", got)
	}
}

func TestNormalizeTFTAugmentLevel(t *testing.T) {
	cases := map[string]string{
		`1`: "kSilver", `"silver"`: "kSilver", `"kSilver"`: "kSilver",
		`2`: "kGold", `"gold"`: "kGold", `"kGold"`: "kGold",
		`3`: "kPrismatic", `"prismatic"`: "kPrismatic", `"kPrismatic"`: "kPrismatic",
		`0`: "", `null`: "", `"unknown"`: "",
	}
	for raw, want := range cases {
		if got := normalizeTFTAugmentLevel(json.RawMessage(raw)); got != want {
			t.Errorf("normalizeTFTAugmentLevel(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestTFTAugmentIconURLs(t *testing.T) {
	got := tftAugmentIconURLs("ASSETS/UX/TFT/AUGMENTS/ICON.TEX")
	if len(got) != 1 || got[0] != "https://raw.communitydragon.org/latest/game/assets/ux/tft/augments/icon.png" {
		t.Fatalf("unexpected icon URL: %#v", got)
	}
}

func TestAugmentIndexesAreStoredAndReadPerSet(t *testing.T) {
	root := t.TempDir()
	service := NewTFTService(config.TFTConfig{}, root)
	older := TFTAugmentIndex{Version: 1, SetNumber: 15, GameVersion: "16.2", AugmentCount: 1, Augments: []TFTAugmentRecord{{APIName: "Set15_Augment", Name: "旧赛季海克斯", Level: "kSilver"}}}
	newer := TFTAugmentIndex{Version: 1, SetNumber: 16, GameVersion: "16.3", AugmentCount: 1, Augments: []TFTAugmentRecord{{APIName: "Set16_Augment", Name: "新赛季海克斯"}}}
	if err := writeTFTAugmentIndex(service.augmentSetIndexPath(15), older); err != nil {
		t.Fatal(err)
	}
	if err := writeTFTAugmentIndex(service.augmentSetIndexPath(16), newer); err != nil {
		t.Fatal(err)
	}

	got, err := service.GetAugmentIndex()
	if err != nil {
		t.Fatal(err)
	}
	if got.SetNumber != 16 || got.GameVersion != "16.3" {
		t.Fatalf("expected newest Set 16 index, got Set %d version %q", got.SetNumber, got.GameVersion)
	}
	for setNumber, want := range map[int]string{15: "旧赛季海克斯", 16: "新赛季海克斯"} {
		raw, err := os.ReadFile(service.augmentSetIndexPath(setNumber))
		if err != nil {
			t.Fatalf("Set %d index missing: %v", setNumber, err)
		}
		var index TFTAugmentIndex
		if err := json.Unmarshal(raw, &index); err != nil {
			t.Fatal(err)
		}
		if index.SetNumber != setNumber || len(index.Augments) != 1 || index.Augments[0].Name != want {
			t.Fatalf("Set %d index was overwritten: %#v", setNumber, index)
		}
	}
}

func TestResetAugmentIndexOnlyRemovesAugmentResources(t *testing.T) {
	root := t.TempDir()
	service := NewTFTService(config.TFTConfig{}, root)
	paths := []string{
		filepath.Join(root, "data", "augments", "sets", "set15", "index.json"),
		filepath.Join(root, "data", "augments", "sets", "set16", "index.json"),
		filepath.Join(root, "data", "augments", "cards", "card.json"),
		filepath.Join(root, "data", "augments", "screenshots", "shot.png"),
		filepath.Join(root, "cache", "augments", "sets", "set15", "icon.png"),
		filepath.Join(root, "data", "history", "keep.json"),
		filepath.Join(root, "cache", "rank-icons", "iron.png"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.ResetAugmentIndex(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths[:5] {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("augment resource still exists: %s", path)
		}
	}
	for _, path := range paths[5:] {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unrelated resource was removed: %s: %v", path, err)
		}
	}
}

func TestTFTCaptureRegionPersistsInModuleData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tft")
	service := NewTFTService(config.DefaultTFTConfig(), root)
	want := TFTCaptureRegion{X: 120, Y: 80, Width: 640, Height: 360}
	got, err := service.UpdateCaptureRegion(want)
	if err != nil { t.Fatal(err) }
	if got != want { t.Fatalf("saved region = %+v, want %+v", got, want) }
	loaded, err := service.GetCaptureRegion()
	if err != nil { t.Fatal(err) }
	if loaded != want { t.Fatalf("loaded region = %+v, want %+v", loaded, want) }
	if _, err := os.Stat(filepath.Join(root, "data", "capture", "region.json")); err != nil { t.Fatalf("region must be stored under TFT data: %v", err) }
}
func TestTFTCaptureRegionRejectsInvalidBounds(t *testing.T) {
	service := NewTFTService(config.DefaultTFTConfig(), t.TempDir())
	for _, region := range []TFTCaptureRegion{{X:-1,Y:0,Width:100,Height:100},{X:0,Y:0,Width:79,Height:100},{X:0,Y:0,Width:4097,Height:100}} {
		if _, err := service.UpdateCaptureRegion(region); err == nil { t.Fatalf("expected invalid region rejection: %+v", region) }
	}
}
func TestTFTSetNumberFromVersion(t *testing.T) {
	for version, want := range map[string]int{"18.7.0":18, "19.1.0":19, "16.12":16} {
		got, err := tftSetNumberFromVersion(version)
		if err != nil || got != want { t.Errorf("tftSetNumberFromVersion(%q) = %d, %v; want %d", version, got, err, want) }
	}
	if _, err := tftSetNumberFromVersion("unknown"); err == nil { t.Fatal("expected invalid version to fail") }
}
func TestTFTAugmentIconURLsStripTextureExtensions(t *testing.T) {
	for _, input := range []string{"ASSETS/UX/TFT/AUGMENTS/ICON.DDS", "ASSETS/UX/TFT/AUGMENTS/ICON.PNG"} {
		got := tftAugmentIconURLs(input)
		if len(got) != 1 || got[0] != "https://raw.communitydragon.org/latest/game/assets/ux/tft/augments/icon.png" {
			t.Errorf("unexpected URL for %q: %#v", input, got)
		}
	}
}
