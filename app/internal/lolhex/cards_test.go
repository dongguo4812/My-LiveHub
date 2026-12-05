package lolhex

import (
	"os"
	"path/filepath"
	"testing"
)

func newTestCardStore(t *testing.T) (*HexCardStore, string) {
	t.Helper()
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache", "lolhex")
	screenshots := filepath.Join(cacheDir, "screenshots", "inbox")
	if err := os.MkdirAll(screenshots, 0755); err != nil {
		t.Fatal(err)
	}
	store, err := NewHexCardStore(filepath.Join(root, "cache", "lolhex", "state.json"), screenshots)
	if err != nil {
		t.Fatal(err)
	}
	return store, screenshots
}

func TestHexCardStoreAppendDeduplicatesAndCapsAt100(t *testing.T) {
	store, _ := newTestCardStore(t)
	for i := 0; i < 105; i++ {
		_, err := store.Append(HexCard{Key: string(rune('a' + i)), Filename: filepath.Base(string(rune('a'+i)) + ".png")})
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != maxHexCards {
		t.Fatalf("card count = %d, want %d", len(state.Cards), maxHexCards)
	}
	first := state.Cards[0]
	if _, err := store.Append(first); err != nil {
		t.Fatal(err)
	}
	after, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Cards) != maxHexCards {
		t.Fatalf("duplicate append changed card count: %d", len(after.Cards))
	}
}

func TestHexCardStoreDeleteRemovesScreenshot(t *testing.T) {
	store, screenshots := newTestCardStore(t)
	path := filepath.Join(screenshots, "GameShot_one.png")
	if err := os.WriteFile(path, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(HexCard{Key: "card-1", Filename: "GameShot_one.png"}); err != nil {
		t.Fatal(err)
	}
	state, err := store.Delete("card-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("cards after delete = %d, want 0", len(state.Cards))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("screenshot still exists, stat error = %v", err)
	}
}

func TestHexCardStoreMoveAndClear(t *testing.T) {
	store, screenshots := newTestCardStore(t)
	if err := os.WriteFile(filepath.Join(screenshots, "keep-me.txt"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(screenshots, "GameShot_stale.png.123.deleting"), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, card := range []HexCard{{Key: "one", Filename: "GameShot_one.png"}, {Key: "two", Filename: "GameShot_two.png"}} {
		if _, err := store.Append(card); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(screenshots, card.Filename), []byte("png"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state, err := store.Move("two", -1)
	if err != nil {
		t.Fatal(err)
	}
	if state.Cards[0].Key != "two" {
		t.Fatalf("move order = %#v", state.Cards)
	}
	state, err = store.Clear()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("cards after clear = %d, want 0", len(state.Cards))
	}
	entries, err := os.ReadDir(screenshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep-me.txt" {
		t.Fatalf("clear removed unrelated files or retained screenshots: %#v", entries)
	}
}

func TestHexCardStoreLoadPreservesVersionTwoOrder(t *testing.T) {
	store, _ := newTestCardStore(t)
	if _, err := store.Append(HexCard{Key: "first", Filename: "first.png"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(HexCard{Key: "second", Filename: "second.png"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewHexCardStore(store.statePath, store.screenshotDir)
	if err != nil {
		t.Fatal(err)
	}
	state, err := reloaded.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 2 || state.Cards[0].Key != "first" || state.Cards[1].Key != "second" {
		t.Fatalf("reloaded order changed: %#v", state.Cards)
	}
}

func TestHexCardStoreUpdateLevelsRepairsExistingCards(t *testing.T) {
	store, _ := newTestCardStore(t)
	if _, err := store.Append(HexCard{Key: "card", Filename: "card.png", AugmentID: "augment-1", Level: ""}); err != nil {
		t.Fatal(err)
	}
	state, err := store.UpdateLevels(map[string]HexAsset{
		"augment-1": {ID: "augment-1", Name: "火焰飞弹", Level: "kPrismatic"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 1 || state.Cards[0].Level != "kPrismatic" {
		t.Fatalf("saved card quality was not repaired: %#v", state.Cards)
	}
}


func TestHexCardStoreRecoversCorruptStateWithBackup(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "cache", "lolhex", "state.json")
	screenshotDir := filepath.Join(root, "cache", "lolhex", "screenshots", "inbox")
	if err := os.MkdirAll(filepath.Dir(statePath), 0755); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte(`{"cards":[{"filename":42}],`)
	if err := os.WriteFile(statePath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewHexCardStore(statePath, screenshotDir)
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 0 {
		t.Fatalf("corrupt state should recover as empty: %#v", state.Cards)
	}
	backups, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("corrupt state backup count = %d, want 1", len(backups))
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != string(corrupt) {
		t.Fatalf("corrupt backup changed: %q", backup)
	}
}

func TestHexCardStoreLazyLoadPreservesCorruptStateBackup(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "cache", "lolhex", "state.json")
	screenshotDir := filepath.Join(root, "cache", "lolhex", "screenshots", "inbox")
	if err := os.MkdirAll(filepath.Dir(statePath), 0755); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte(`{"cards":[`)
	if err := os.WriteFile(statePath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewHexCardStore(statePath, screenshotDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(HexCard{Key: "new", Filename: "GameShot_new.png"}); err != nil {
		t.Fatal(err)
	}
	backups, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("lazy-load corrupt state backup count = %d, want 1", len(backups))
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != string(corrupt) {
		t.Fatalf("lazy-load corrupt backup changed: %q", backup)
	}
	state, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cards) != 1 || state.Cards[0].Key != "new" {
		t.Fatalf("card store did not recover for append: %#v", state.Cards)
	}
}
