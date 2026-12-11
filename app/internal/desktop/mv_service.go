package desktop

import (
	"errors"
	"strings"
	"sync"

	"github.com/dongguo4812/My-LiveHub/app/internal/mv"
)

// MVService exposes MV-domain operations to Wails. Local favorites are stored
// independently from music playlists and NetEase account credentials.
type MVService struct {
	favorites *mv.FavoritesStore
	mu        sync.RWMutex
	running   bool
}

func NewMVService(cacheDir string) (*MVService, error) {
	favorites, err := mv.NewFavoritesStore(cacheDir)
	if err != nil {
		return nil, err
	}
	return &MVService{favorites: favorites}, nil
}

func (s *MVService) setRunning(running bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.running = running
	s.mu.Unlock()
}

func (s *MVService) GetMVStatus() MVStatus {
	if s == nil {
		return MVStatus{}
	}
	s.mu.RLock()
	running := s.running
	s.mu.RUnlock()
	return MVStatus{Running: running, FavoriteSource: "local"}
}

func (s *MVService) ListLocalMVFavorites() ([]mv.Favorite, error) {
	if s == nil || s.favorites == nil {
		return nil, errors.New("MV favorites service is unavailable")
	}
	return s.favorites.List()
}

func (s *MVService) AddLocalMVFavorite(id, title, artist, coverURL string, durationMS int64) (mv.Favorite, error) {
	if s == nil || s.favorites == nil {
		return mv.Favorite{}, errors.New("MV favorites service is unavailable")
	}
	return s.favorites.Add(mv.Favorite{
		ID: id, Title: title, Artist: artist, CoverURL: coverURL, DurationMS: durationMS,
	})
}

func (s *MVService) RemoveLocalMVFavorite(id string) (bool, error) {
	if s == nil || s.favorites == nil {
		return false, errors.New("MV favorites service is unavailable")
	}
	return s.favorites.Remove(strings.TrimSpace(id))
}

type MVStatus struct {
	Running        bool   `json:"running"`
	LoggedIn       bool   `json:"logged_in"`
	AccountName    string `json:"account_name,omitempty"`
	FavoriteSource string `json:"favorite_source"`
}
