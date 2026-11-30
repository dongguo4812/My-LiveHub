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

func TestTFTAugmentIconURLs(t *testing.T) {
	got := tftAugmentIconURLs("ASSETS/UX/TFT/AUGMENTS/ICON.TEX")
	if len(got) != 1 || got[0] != "https://raw.communitydragon.org/latest/game/assets/ux/tft/augments/icon.png" {
		t.Fatalf("unexpected icon URL: %#v", got)
	}
}

func TestAugmentIndexesAreStoredAndReadPerSet(t *testing.T) {
	root := t.TempDir()
	service := NewTFTService(config.TFTConfig{}, root)
	older := TFTAugmentIndex{Version: 1, SetNumber: 15, GameVersion: "16.2", AugmentCount: 1, Augments: []TFTAugmentRecord{{APIName: "Set15_Augment", Name: "旧赛季海克斯"}}}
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
