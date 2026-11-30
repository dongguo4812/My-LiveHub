package tft

import (\n\t"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"os"
	"path/filepath"
	"testing"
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

func TestResetAugmentIndexOnlyRemovesAugmentResources(t *testing.T) {
	root := t.TempDir()
	service := NewTFTService(config.TFTConfig{}, root)
	paths := []string{
		filepath.Join(root, "data", "augments", "index.json"),
		filepath.Join(root, "data", "augments", "cards", "card.json"),
		filepath.Join(root, "data", "augments", "screenshots", "shot.png"),
		filepath.Join(root, "cache", "augments", "set1", "icon.png"),
		filepath.Join(root, "data", "history", "keep.json"),
		filepath.Join(root, "cache", "rank-icons", "iron.png"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil { t.Fatal(err) }
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil { t.Fatal(err) }
	}
	if err := service.ResetAugmentIndex(); err != nil { t.Fatal(err) }
	for _, path := range paths[:4] {
		if _, err := os.Stat(path); !os.IsNotExist(err) { t.Fatalf("augment resource still exists: %s", path) }
	}
	for _, path := range paths[4:] {
		if _, err := os.Stat(path); err != nil { t.Fatalf("unrelated resource was removed: %s: %v", path, err) }
	}
}
