package desktop

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// AttachMVPlayerWindowApplication connects the independent MV player window
// to the Wails application. The player remains isolated from music/Bilibili state.
func AttachMVPlayerWindowApplication(service *MVService, app *application.App) {
	if service == nil {
		return
	}
	service.mu.Lock()
	service.app = app
	service.mu.Unlock()
}

// OpenMVPlayerWindow opens or reuses the dedicated MV playback window.
func (s *MVService) OpenMVPlayerWindow(id, title, artist, cover, queue string, queueIndex int) error {
	if err := s.ensureRunning(); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("MV ID 不能为空")
	}
	if queueIndex < 0 {
		queueIndex = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app == nil {
		return errors.New("MV 播放窗口尚未初始化")
	}

	values := url.Values{}
	values.Set("id", id)
	values.Set("title", title)
	values.Set("artist", artist)
	values.Set("cover", cover)
	values.Set("from", "/mv")
	if queue != "" {
		values.Set("queue", queue)
		values.Set("queueIndex", strconv.Itoa(queueIndex))
	}
	targetURL := "/#/mv/player?" + values.Encode()

	if s.playerWindow != nil {
		s.playerWindow.SetURL(targetURL)
		s.playerWindow.Show()
		s.playerWindow.Focus()
		return nil
	}

	window := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:        "mv-player-window",
		Title:       "MV播放器",
		Width:       960,
		Height:      540,
		MinWidth:    270,
		MinHeight:   540,
		MaxHeight:   540,
		Frameless:   true,
		AlwaysOnTop: false,
		URL:         targetURL,
	})
	window.Center()
	s.playerWindow = window
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		s.mu.Lock()
		if s.playerWindow == window {
			s.playerWindow = nil
		}
		s.mu.Unlock()
	})
	return nil
}

// ResizeMVPlayerWindow changes only the player window width. Its height is locked
// by the window options so the video aspect ratio can be matched without vertical resizing.
func (s *MVService) ResizeMVPlayerWindow(width int) {
	if s == nil || width <= 0 {
		return
	}
	s.mu.RLock()
	window := s.playerWindow
	s.mu.RUnlock()
	if window == nil {
		return
	}
	_, height := window.Size()
	if height <= 0 {
		height = 540
	}
	window.SetSize(width, height)
}

// CloseMVPlayerWindow closes only the independent MV player window.
func (s *MVService) CloseMVPlayerWindow() {
	if s == nil {
		return
	}
	s.mu.RLock()
	window := s.playerWindow
	s.mu.RUnlock()
	if window != nil {
		window.Close()
	}
}

// CloseMVPlayerWindowForShutdown closes the player during application shutdown.
func (s *MVService) CloseMVPlayerWindowForShutdown() {
	s.CloseMVPlayerWindow()
}
