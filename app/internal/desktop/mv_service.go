package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/mv"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type MVService struct {
	favorites *mv.FavoritesStore
	api       *mv.APIClient
	auth      *mv.AuthManager
	mu        sync.RWMutex
	running   bool
	app *application.App
	playerWindow *application.WebviewWindow
	playbackState MVPlaybackState
}

func NewMVService(cacheDir, secureDir string) (*MVService, error) {
	favorites, err := mv.NewFavoritesStore(cacheDir)
	if err != nil {
		return nil, err
	}
	credentialStore, err := mv.NewDPAPICredentialStoreAt(secureDir)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{Timeout: 25 * time.Second}
	auth, err := mv.NewAuthManager(credentialStore, httpClient)
	if err != nil {
		return nil, err
	}
	return &MVService{favorites: favorites, api: mv.NewAPIClient(httpClient), auth: auth}, nil
}

func (s *MVService) setRunning(running bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.running = running
	s.mu.Unlock()
}

func (s *MVService) isRunning() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

func (s *MVService) ensureRunning() error {
	if s == nil || !s.isRunning() {
		return errors.New("MV 模块尚未启动")
	}
	return nil
}

func (s *MVService) GetMVStatus() (MVStatus, error) {
	if s == nil || s.auth == nil {
		return MVStatus{}, errors.New("MV service is unavailable")
	}
	status := MVStatus{Running: s.isRunning(), FavoriteSource: "local"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	account, err := s.auth.CurrentAccount(ctx)
	if err != nil {
		return status, err
	}
	if account != nil && account.IsLogin {
		status.LoggedIn = true
		status.AccountName = account.Name
		status.FavoriteSource = "netease"
	}
	return status, nil
}

func (s *MVService) BeginNetEaseLogin() (mv.LoginSession, error) {
	if err := s.ensureRunning(); err != nil { return mv.LoginSession{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.auth.BeginLogin(ctx)
}

func (s *MVService) PollNetEaseLogin(sessionID string) (mv.LoginStatus, error) {
	if err := s.ensureRunning(); err != nil { return mv.LoginStatus{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.auth.PollLogin(ctx, strings.TrimSpace(sessionID))
}

func (s *MVService) GetNetEaseAccount() (*mv.Account, error) {
	if s == nil || s.auth == nil { return nil, errors.New("MV authentication service is unavailable") }
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return s.auth.CurrentAccount(ctx)
}

func (s *MVService) LogoutNetEase() error {
	if s == nil || s.auth == nil { return errors.New("MV authentication service is unavailable") }
	return s.auth.Logout()
}

func (s *MVService) SearchMV(keyword string, limit, offset int) (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.Search(ctx, keyword, limit, offset, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) ListLatestMV(area string, limit int) (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.Latest(ctx, area, limit, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) ListAllMV(area, kind, order string, limit, offset int) (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.ListAll(ctx, area, kind, order, limit, offset, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) ListExclusiveMV(limit, offset int) (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.Exclusive(ctx, limit, offset, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) ListPersonalizedMV() (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.Personalized(ctx, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) ListTopMV(area string, limit, offset int) (mv.MVPage, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVPage{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVPage{}, err }
	result, err := s.api.Top(ctx, area, limit, offset, cookie)
	if err != nil { return mv.MVPage{}, err }
	return mv.ExtractMVPage(result), nil
}

func (s *MVService) GetMVDetail(id string) (map[string]any, error) {
	if err := s.ensureRunning(); err != nil { return nil, err }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return nil, err }
	return s.api.Detail(ctx, id, cookie)
}

func (s *MVService) GetMVPlaybackURL(id string, quality int) (map[string]any, error) {
	if err := s.ensureRunning(); err != nil { return nil, err }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return nil, err }
	return s.api.PlaybackURL(ctx, id, quality, cookie)
}

func (s *MVService) ListMVFavorites(limit, offset int) (mv.MVFavoritesSnapshot, error) {
	if err := s.ensureRunning(); err != nil { return mv.MVFavoritesSnapshot{}, err }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return mv.MVFavoritesSnapshot{}, err }
	if cookie == "" {
		items, err := s.favorites.List()
		return mv.MVFavoritesSnapshot{Source: "local", LoggedIn: false, Items: items}, err
	}
	result, err := s.api.ListSubscribed(ctx, limit, offset, cookie)
	if err != nil { return mv.MVFavoritesSnapshot{}, err }
	items := mv.ExtractMVItems(result)
	favorites := make([]mv.Favorite, 0, len(items))
	for _, item := range items {
		favorites = append(favorites, mv.Favorite{
			ID: item.ID, Title: item.Title, Artist: item.Artist,
			CoverURL: item.CoverURL, DurationMS: item.DurationMS,
		})
	}
	return mv.MVFavoritesSnapshot{Source: "netease", LoggedIn: true, Items: favorites}, nil
}

func (s *MVService) ToggleMVFavorite(item mv.MVItem, favorited bool) (bool, error) {
	if err := s.ensureRunning(); err != nil { return false, err }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cookie, err := s.auth.SessionCookie(ctx)
	if err != nil { return false, err }
	if cookie == "" {
		if favorited {
			_, err = s.favorites.Add(mv.Favorite{
				ID: item.ID, Title: item.Title, Artist: item.Artist,
				CoverURL: item.CoverURL, DurationMS: item.DurationMS,
			})
			return err == nil, err
		}
		_, err = s.favorites.Remove(item.ID)
		return false, err
	}
	if _, err := s.api.Subscribe(ctx, item.ID, favorited, cookie); err != nil {
		return false, err
	}
	return favorited, nil
}

func (s *MVService) ListLocalMVFavorites() ([]mv.Favorite, error) {
	if s == nil || s.favorites == nil { return nil, errors.New("MV favorites service is unavailable") }
	return s.favorites.List()
}

func (s *MVService) AddLocalMVFavorite(id, title, artist, coverURL string, durationMS int64) (mv.Favorite, error) {
	if s == nil || s.favorites == nil { return mv.Favorite{}, errors.New("MV favorites service is unavailable") }
	return s.favorites.Add(mv.Favorite{
		ID: id, Title: title, Artist: artist, CoverURL: coverURL, DurationMS: durationMS,
	})
}

func (s *MVService) RemoveLocalMVFavorite(id string) (bool, error) {
	if s == nil || s.favorites == nil { return false, errors.New("MV favorites service is unavailable") }
	return s.favorites.Remove(strings.TrimSpace(id))
}

type MVStatus struct {
	Running        bool   `json:"running"`
	LoggedIn       bool   `json:"logged_in"`
	AccountName    string `json:"account_name,omitempty"`
	FavoriteSource string `json:"favorite_source"`
}


// MVPlaybackState is the single authoritative playback queue/state shared by
// the main window and the independent MV player window.
type MVPlaybackState struct {
	Queue        []mv.MVItem `json:"queue"`
	CurrentID    string      `json:"currentId"`
	CurrentIndex int         `json:"currentIndex"`
	Playing      bool        `json:"playing"`
	UpdatedAt    int64       `json:"updatedAt"`
}

const (
	mvPlaybackStateEvent = "mv:playback-state"
	mvPlayerCommandEvent = "mv:player-command"
)

// GetMVPlaybackState returns the current application-wide MV playback state.
func (s *MVService) GetMVPlaybackState() MVPlaybackState {
	if s == nil {
		return MVPlaybackState{Queue: []mv.MVItem{}, CurrentIndex: -1}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := s.playbackState
	state.Queue = append([]mv.MVItem(nil), state.Queue...)
	if state.Queue == nil {
		state.Queue = []mv.MVItem{}
	}
	if state.UpdatedAt == 0 {
		state.CurrentIndex = -1
	}
	return state
}

// SetMVPlaybackState updates the authoritative state and broadcasts the same
// snapshot to every Wails window.
func (s *MVService) SetMVPlaybackState(queueJSON, currentID string, currentIndex int, playing bool) (MVPlaybackState, error) {
	if s == nil {
		return MVPlaybackState{}, errors.New("MV service is unavailable")
	}
	var queue []mv.MVItem
	if strings.TrimSpace(queueJSON) != "" {
		if err := json.Unmarshal([]byte(queueJSON), &queue); err != nil {
			return MVPlaybackState{}, errors.New("MV 播放队列格式无效: " + err.Error())
		}
	}
	if queue == nil {
		queue = []mv.MVItem{}
	}
	currentID = strings.TrimSpace(currentID)
	if currentIndex < 0 || currentIndex >= len(queue) {
		currentIndex = -1
	}
	if currentID != "" {
		for index := range queue {
			if queue[index].ID == currentID {
				currentIndex = index
				break
			}
		}
	}
	if currentIndex >= 0 {
		currentID = queue[currentIndex].ID
	}
	state := MVPlaybackState{
		Queue: queue, CurrentID: currentID, CurrentIndex: currentIndex,
		Playing: playing, UpdatedAt: time.Now().UnixMilli(),
	}
	s.mu.Lock()
	s.playbackState = state
	app := s.app
	s.mu.Unlock()
	if app != nil {
		app.Event.Emit(mvPlaybackStateEvent, state)
	}
	return state, nil
}

// SendMVPlayerCommand forwards a playback command through Wails' application
// event bus so it reaches the independent player WebView.
func (s *MVService) SendMVPlayerCommand(command string) error {
	if s == nil {
		return errors.New("MV service is unavailable")
	}
	switch strings.TrimSpace(command) {
	case "play", "pause", "previous", "next":
	default:
		return errors.New("不支持的 MV 播放命令")
	}
	s.mu.RLock()
	app := s.app
	s.mu.RUnlock()
	if app == nil {
		return errors.New("MV 播放窗口尚未初始化")
	}
	app.Event.Emit(mvPlayerCommandEvent, command)
	return nil
}
