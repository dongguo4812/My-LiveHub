package desktop

import (
	"errors"
	"sync"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type MusicLyricsWindowState struct {
	IsOpen bool `json:"is_open"`
}

type MusicLyricsWindowService struct {
	music  *MusicService
	mu     sync.RWMutex
	app    *application.App
	window *application.WebviewWindow
	logger logging.Logger
}

func (s *MusicLyricsWindowService) SetLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "music")
}

func (s *MusicLyricsWindowService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "music") }
	logger.Printf(format, args...)
}

func NewMusicLyricsWindowService(musicService *MusicService) *MusicLyricsWindowService {
	service := &MusicLyricsWindowService{music: musicService}
	if musicService != nil {
		musicService.setPlaybackSnapshotEmitter(service.pushPlaybackSnapshot)
	}
	return service
}

// pushPlaybackSnapshot targets only the desktop lyrics WebView. ExecJS uses
// Wails' native window bridge; it does not create an HTTP binding request or
// broadcast the payload to unrelated WebViews.
func (s *MusicLyricsWindowService) pushPlaybackSnapshot(snapshot music.PlaybackSnapshot) {
	if s == nil { return }
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.window != nil {
		ExecWindowJSON(s.window, "mylivehub:lyrics-playback", snapshot)
	}
}

func AttachMusicLyricsWindowApplication(s *MusicLyricsWindowService, app *application.App) {
	if s == nil { return }
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

func (s *MusicLyricsWindowService) OpenWindow() error {
	s.logf("[桌面歌词] 用户操作：OpenWindow")
	if s == nil { return errors.New("桌面歌词窗口服务不可用") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app == nil { return errors.New("桌面窗口服务尚未初始化") }
	if s.window != nil {
		s.window.Show()
		s.window.Focus()
		return nil
	}
	window := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "music-lyrics-overlay",
		Title: "",
		Width: 820,
		Height: 190,
		MinWidth: 420,
		MinHeight: 130,
		Frameless: true,
		DisableResize: false,
		BackgroundType: application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		URL: "/#/music/lyrics-overlay",
		Windows: application.WindowsWindow{DisableFramelessWindowDecorations: true},
	})
	s.window = window
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		s.mu.Lock()
		if s.window == window { s.window = nil }
		s.mu.Unlock()
	})
	window.Center()
	window.SetAlwaysOnTop(true)
	window.Show()
	return nil
}

func (s *MusicLyricsWindowService) CloseWindow() {
	log.Printf("[桌面歌词] 用户操作：CloseWindow")
	if s == nil { return }
	s.mu.Lock()
	window := s.window
	s.window = nil
	s.mu.Unlock()
	if window != nil { window.Close() }
}

func (s *MusicLyricsWindowService) CloseWindowForShutdown() {
	s.CloseWindow()
}

func (s *MusicLyricsWindowService) GetWindowState() MusicLyricsWindowState {
	if s == nil { return MusicLyricsWindowState{} }
	s.mu.RLock()
	defer s.mu.RUnlock()
	return MusicLyricsWindowState{IsOpen: s.window != nil}
}
