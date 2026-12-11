package mv

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFavoritesPersistAcrossStoreInstances(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFavoritesStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	added, err := store.Add(Favorite{ID: "123", Title: "Test MV", Artist: "Artist", CoverURL: "https://example.com/cover.jpg", DurationMS: 90000})
	if err != nil {
		t.Fatal(err)
	}
	if added.AddedAt.IsZero() {
		t.Fatal("AddedAt was not set")
	}

	reopened, err := NewFavoritesStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	items, err := reopened.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "123" || items[0].Title != "Test MV" {
		t.Fatalf("unexpected persisted favorites: %#v", items)
	}
}

func TestFavoritesAddIsIdempotentAndPreservesAddedAt(t *testing.T) {
	store, err := NewFavoritesStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Add(Favorite{ID: "123", Title: "Original"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Add(Favorite{ID: "123", Title: "Updated"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Title != "Updated" {
		t.Fatalf("title was not refreshed: %#v", second)
	}
	if !second.AddedAt.Equal(first.AddedAt) {
		t.Fatalf("AddedAt changed: first=%v second=%v", first.AddedAt, second.AddedAt)
	}
	items, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("duplicate favorite created: %d", len(items))
	}
}

func TestFavoritesRemoveDoesNotAffectOtherItems(t *testing.T) {
	store, err := NewFavoritesStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []Favorite{{ID: "1", Title: "One"}, {ID: "2", Title: "Two"}} {
		if _, err := store.Add(item); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := store.Remove("1")
	if err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Fatal("expected item to be removed")
	}
	removed, err = store.Remove("missing")
	if err != nil || removed {
		t.Fatalf("unexpected second remove result: removed=%v err=%v", removed, err)
	}
	items, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "2" {
		t.Fatalf("other favorites were changed: %#v", items)
	}
}

func TestFavoritesRejectInvalidInputAndCorruptStorage(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFavoritesStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(Favorite{ID: "1", Title: "bad", CoverURL: "file:///secret"}); err == nil {
		t.Fatal("expected invalid cover URL to be rejected")
	}
	if err := os.WriteFile(filepath.Join(dir, "favorites.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(); err == nil {
		t.Fatal("expected corrupt storage to be reported")
	}
}

func TestFavoritesOrderingNewestFirst(t *testing.T) {
	store, err := NewFavoritesStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	if _, err := store.Add(Favorite{ID: "old", Title: "Old", AddedAt: older}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(Favorite{ID: "new", Title: "New"}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "new" {
		t.Fatalf("unexpected order: %#v", items)
	}
}
