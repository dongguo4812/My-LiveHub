package mv

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	favoritesFileLimit = 16 << 20
	favoritesLimit = 2000
)

type Favorite struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Artist     string    `json:"artist,omitempty"`
	CoverURL   string    `json:"cover_url,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	AddedAt    time.Time `json:"added_at"`
}

// FavoritesStore owns only the local MV collection. It has no dependency on
// the NetEase account session, so login/logout can never replace this data.
type FavoritesStore struct {
	path string
	mu   sync.Mutex
}

func NewFavoritesStore(cacheDir string) (*FavoritesStore, error) {
	cacheDir = strings.TrimSpace(cacheDir)
	if cacheDir == "" {
		return nil, errors.New("MV favorites cache directory is required")
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("create MV favorites directory: %w", err)
	}
	return &FavoritesStore{path: filepath.Join(cacheDir, "favorites.json")}, nil
}

func (s *FavoritesStore) List() ([]Favorite, error) {
	if s == nil || s.path == "" {
		return nil, errors.New("MV favorites store is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].AddedAt.After(items[j].AddedAt) })
	return items, nil
}

func (s *FavoritesStore) Contains(id string) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, errors.New("MV ID is required")
	}
	items, err := s.List()
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// Add is idempotent by MV ID. Re-adding an item refreshes its display metadata
// without changing its original AddedAt timestamp.
func (s *FavoritesStore) Add(item Favorite) (Favorite, error) {
	if s == nil || s.path == "" {
		return Favorite{}, errors.New("MV favorites store is unavailable")
	}
	item.ID = strings.TrimSpace(item.ID)
	item.Title = strings.TrimSpace(item.Title)
	item.Artist = strings.TrimSpace(item.Artist)
	item.CoverURL = strings.TrimSpace(item.CoverURL)
	if item.ID == "" || len(item.ID) > 128 {
		return Favorite{}, errors.New("MV ID is empty or too long")
	}
	if item.Title == "" || len([]rune(item.Title)) > 300 {
		return Favorite{}, errors.New("MV title is empty or too long")
	}
	if len([]rune(item.Artist)) > 300 {
		return Favorite{}, errors.New("MV artist is too long")
	}
	if item.DurationMS < 0 {
		return Favorite{}, errors.New("MV duration cannot be negative")
	}
	if item.CoverURL != "" {
		parsed, err := url.Parse(item.CoverURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
			return Favorite{}, errors.New("MV cover URL must be a valid HTTP(S) URL")
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.loadLocked()
	if err != nil {
		return Favorite{}, err
	}
	for i := range items {
		if items[i].ID != item.ID {
			continue
		}
		item.AddedAt = items[i].AddedAt
		if item.AddedAt.IsZero() {
			item.AddedAt = time.Now().UTC()
		}
		items[i] = item
		if err := s.saveLocked(items); err != nil {
			return Favorite{}, err
		}
		return item, nil
	}
	if len(items) >= favoritesLimit {
		return Favorite{}, fmt.Errorf("本地 MV 收藏最多保存 %d 条", favoritesLimit)
	}
	if item.AddedAt.IsZero() {
		item.AddedAt = time.Now().UTC()
	}
	items = append(items, item)
	if err := s.saveLocked(items); err != nil {
		return Favorite{}, err
	}
	return item, nil
}

func (s *FavoritesStore) Remove(id string) (bool, error) {
	if s == nil || s.path == "" {
		return false, errors.New("MV favorites store is unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, errors.New("MV ID is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.loadLocked()
	if err != nil {
		return false, err
	}
	for i := range items {
		if items[i].ID != id {
			continue
		}
		items = append(items[:i], items[i+1:]...)
		if err := s.saveLocked(items); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (s *FavoritesStore) loadLocked() ([]Favorite, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Favorite{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read local MV favorites: %w", err)
	}
	if len(data) > favoritesFileLimit {
		return nil, fmt.Errorf("local MV favorites exceed %d bytes", favoritesFileLimit)
	}
	var items []Favorite
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("decode local MV favorites: %w", err)
	}
	if len(items) > favoritesLimit {
		return nil, fmt.Errorf("local MV favorites exceed %d entries", favoritesLimit)
	}
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		items[i].ID = strings.TrimSpace(items[i].ID)
		items[i].Title = strings.TrimSpace(items[i].Title)
		if items[i].ID == "" || items[i].Title == "" {
			return nil, fmt.Errorf("local MV favorite %d has an empty ID or title", i)
		}
		if _, ok := seen[items[i].ID]; ok {
			return nil, fmt.Errorf("local MV favorites contain duplicate ID %q", items[i].ID)
		}
		seen[items[i].ID] = struct{}{}
	}
	if items == nil {
		items = []Favorite{}
	}
	return items, nil
}

func (s *FavoritesStore) saveLocked(items []Favorite) error {
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return fmt.Errorf("encode local MV favorites: %w", err)
	}
	if len(data) > favoritesFileLimit {
		return fmt.Errorf("local MV favorites exceed %d bytes", favoritesFileLimit)
	}
	if err := writeAtomically(s.path, data); err != nil {
		return fmt.Errorf("save local MV favorites: %w", err)
	}
	return nil
}
