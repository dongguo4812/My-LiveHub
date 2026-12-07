package desktop

import (
	"fmt"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type musicPlaybackController interface {
	Pause() error
	Resume() error
	GetPlaybackStatus() (music.PlaybackSnapshot, error)
}

var bilibiliBVPattern = regexp.MustCompile(`^BV[0-9A-Za-z]{10}$`)

type BilibiliWebViewWindowState struct {
	IsOpen bool `json:"is_open"`
}

type BilibiliWebViewPlaybackState struct {
	BVID       string `json:"bvid"`
	IsOpen     bool   `json:"is_open"`
	Title      string `json:"title"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	IsPlaying  bool   `json:"is_playing"`
	IsPaused   bool   `json:"is_paused"`
	IsEnded    bool   `json:"is_ended"`
}

// BilibiliWebViewService opens Bilibili's own player in a Wails WebView2
// window. The remote page receives no service bindings; a narrow origin-checked raw telemetry channel is used.
type BilibiliWebViewService struct {
	mu            sync.RWMutex
	app           *application.App
	configManager *config.Manager
	window        *application.WebviewWindow
	saveBoundsTimer *time.Timer
	music         musicPlaybackController
	resumeMusic   bool
	runtimeReady  bool
	pendingVideoURL string
	playbackState BilibiliWebViewPlaybackState
	playbackStateHandler func(BilibiliWebViewPlaybackState)
	logger logging.Logger
}

func NewBilibiliWebViewService(musicService musicPlaybackController, managers ...*config.Manager) *BilibiliWebViewService {
	service := &BilibiliWebViewService{music: musicService}
	if len(managers) > 0 {
		service.configManager = managers[0]
	}
	return service
}

func (s *BilibiliWebViewService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "bilibili")
}

func ConfigureBilibiliWebViewServiceLogger(s *BilibiliWebViewService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *BilibiliWebViewService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "bilibili") }
	logger.Info(fmt.Sprintf(format, args...))
}
func (s *BilibiliWebViewService) warnf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "bilibili") }
	logger.Warn(fmt.Sprintf(format, args...))
}
func (s *BilibiliWebViewService) errorf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "bilibili") }
	logger.Error(fmt.Sprintf(format, args...))
}

func AttachBilibiliWebViewApplication(s *BilibiliWebViewService, app *application.App) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

func (s *BilibiliWebViewService) OpenVideo(bvid string) error {
	s.logf("[Bilibili网页播放器] 用户操作：OpenVideo")
	if s == nil {
		return errors.New("B 站网页播放器服务不可用")
	}
	bvid = strings.TrimSpace(bvid)
	if !bilibiliBVPattern.MatchString(bvid) {
		return errors.New("请输入有效的 B 站 BV 号")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app == nil {
		return errors.New("桌面窗口服务尚未初始化")
	}
	videoURL := "https://www.bilibili.com/video/" + bvid
	if s.window != nil {
		s.playbackState = BilibiliWebViewPlaybackState{IsOpen: true}
		if !s.runtimeReady {
			s.pendingVideoURL = videoURL
			return nil
		}
		s.window.SetURL(videoURL)
		s.window.Show()
		s.window.Focus()
		return nil
	}

	if s.music != nil {
		snapshot, err := s.music.GetPlaybackStatus()
		if err != nil {
			return errors.New("读取音乐播放状态失败：" + err.Error())
		}
		s.resumeMusic = snapshot.State == music.PlaybackPlaying
		if s.resumeMusic {
			if err := s.music.Pause(); err != nil {
				s.resumeMusic = false
				return errors.New("打开 B 站视频前暂停音乐失败：" + err.Error())
			}
		}
	}

	// Wails queues ExecJS until its local runtime reports ready. Bootstrap
	// this hidden window on the local app origin first, then navigate to
	// Bilibili; the runtime-ready state remains available for later ExecJS
	// calls, while the remote page itself never receives Wails bindings.
	width, height, x, y, hasSavedBounds := s.loadWindowBounds()
	windowOptions := application.WebviewWindowOptions{
		Name:      "bilibili-webview-player",
		Title:     "Bilibili 视频播放器",
		Width:     width,
		Height:    height,
		MinWidth:  800,
		MinHeight: 560,
		Hidden:    true,
		URL:       "/",
	}
	if hasSavedBounds {
		// Apply the saved coordinates as part of native window creation.
		windowOptions.InitialPosition = application.WindowXY
		windowOptions.X = x
		windowOptions.Y = y
	}
	window := s.app.Window.NewWithOptions(windowOptions)
	if !hasSavedBounds {
		window.Center()
	}
	s.window = window
	s.pendingVideoURL = videoURL
	s.playbackState = BilibiliWebViewPlaybackState{IsOpen: true}
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		s.mu.Lock()
		if s.window != window {
			s.mu.Unlock()
			return
		}
		targetURL := s.pendingVideoURL
		s.pendingVideoURL = ""
		s.runtimeReady = true
		s.mu.Unlock()
		if targetURL == "" {
			return
		}
		go func() {
			// Keep the native window hidden while the local bootstrap page is
			// replaced. It must not be shown until Bilibili has finished loading.
			window.SetURL(targetURL)
		}()
	})
	window.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(_ *application.WindowEvent) {
		s.mu.RLock()
		isCurrent := s.window == window && s.runtimeReady
		s.mu.RUnlock()
		if isCurrent {
			// Wails' navigation-completed event has no URL field. Never infer
			// that the Bilibili page is ready from this event alone: ask the
			// currently loaded document to identify its origin via RawMessage.
			window.ExecJS(bilibiliPageReadyHandshakeScript)
		}
	})
	window.OnWindowEvent(events.Common.WindowDidMove, func(_ *application.WindowEvent) {
		s.scheduleWindowBoundsSave(window)
	})
	window.OnWindowEvent(events.Common.WindowDidResize, func(_ *application.WindowEvent) {
		s.scheduleWindowBoundsSave(window)
	})
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		s.handleWindowClosing(window)
	})
	return nil
}

func (s *BilibiliWebViewService) setPlaybackStateHandler(handler func(BilibiliWebViewPlaybackState)) {
	if s == nil { return }
	s.mu.Lock()
	s.playbackStateHandler = handler
	s.mu.Unlock()
}

func (s *BilibiliWebViewService) EnterWebFullscreen() error {
	s.logf("[Bilibili网页播放器] 用户操作：EnterWebFullscreen")
	window := s.currentWindow()
	if window == nil {
		return errors.New("请先打开 B 站网页播放器")
	}
	window.ExecJS(bilibiliWebFullscreenScript)
	return nil
}

func (s *BilibiliWebViewService) ReplayFromStart() error {
	s.logf("[Bilibili网页播放器] 用户操作：ReplayFromStart")
	window := s.currentWindow()
	if window == nil {
		return errors.New("请先打开 B 站网页播放器")
	}
	window.ExecJS(bilibiliReplayFromStartScript)
	return nil
}

func (s *BilibiliWebViewService) currentWindow() *application.WebviewWindow {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.window
}

func (s *BilibiliWebViewService) GetWindowState() BilibiliWebViewWindowState {
	if s == nil {
		return BilibiliWebViewWindowState{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return BilibiliWebViewWindowState{IsOpen: s.window != nil}
}

func (s *BilibiliWebViewService) GetPlaybackState() BilibiliWebViewPlaybackState {
	if s == nil {
		return BilibiliWebViewPlaybackState{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := s.playbackState
	state.IsOpen = s.window != nil
	return state
}

func (s *BilibiliWebViewService) CloseWindow() {
	s.logf("[Bilibili网页播放器] 用户操作：CloseWindow")
	if s == nil {
		return
	}
	window := s.currentWindow()
	if window != nil {
		// Let the native close lifecycle run. Hiding first can leave some
		// WebView2 hosts in a hidden-but-still-open state.
		window.Close()
	}
}

func (s *BilibiliWebViewService) CloseWindowForShutdown() {
	s.CloseWindow()
}


func (s *BilibiliWebViewService) loadWindowBounds() (width, height, x, y int, saved bool) {
	width, height = 1280, 800
	if s == nil || s.configManager == nil {
		return
	}
	value, err := config.LoadTyped[config.BilibiliConfig](s.configManager, "bilibili.json", func(value config.BilibiliConfig) error { return value.Validate() })
	if err != nil || !value.VideoWindowBoundsSaved {
		return
	}
	if value.VideoWindowWidth < 800 || value.VideoWindowWidth > 7680 ||
		value.VideoWindowHeight < 560 || value.VideoWindowHeight > 4320 {
		return
	}
	width, height = value.VideoWindowWidth, value.VideoWindowHeight
	x, y = value.VideoWindowX, value.VideoWindowY

	// If the monitor used last time is no longer connected, keep the window
	// reachable by moving it onto the primary screen's work area.
	visible := false
	if s.app != nil {
		for _, screen := range s.app.Screen.GetAll() {
			area := screen.WorkArea
			if area.Width <= 0 || area.Height <= 0 {
				area = screen.Bounds
			}
			visibleWidth := min(x+width, area.X+area.Width) - max(x, area.X)
			visibleHeight := min(y+height, area.Y+area.Height) - max(y, area.Y)
			if visibleWidth >= 100 && visibleHeight >= 100 {
				visible = true
				break
			}
		}
		if !visible {
			if primary := s.app.Screen.GetPrimary(); primary != nil {
				area := primary.WorkArea
				if area.Width <= 0 || area.Height <= 0 {
					area = primary.Bounds
				}
				width = min(width, area.Width)
				height = min(height, area.Height)
				x = area.X + (area.Width-width)/2
				y = area.Y + (area.Height-height)/2
			}
		}
	}
	return width, height, x, y, true
}

func (s *BilibiliWebViewService) scheduleWindowBoundsSave(window *application.WebviewWindow) {
	if s == nil || window == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.window != window {
		return
	}
	if s.saveBoundsTimer != nil {
		s.saveBoundsTimer.Stop()
	}
	// Persist after the user finishes dragging/resizing instead of relying
	// solely on the native close event.
	s.saveBoundsTimer = time.AfterFunc(350*time.Millisecond, func() {
		s.persistWindowBounds(window)
	})
}

func (s *BilibiliWebViewService) persistWindowBounds(window *application.WebviewWindow) {
	if s == nil || window == nil || window.IsMaximised() || window.IsFullscreen() {
		return
	}
	s.mu.RLock()
	isCurrent := s.window == window
	s.mu.RUnlock()
	if !isCurrent {
		return
	}
	x, y := window.Position()
	width, height := window.Size()
	if width < 800 || height < 560 {
		return
	}
	if err := s.saveWindowBounds(x, y, width, height); err != nil {
		s.errorf("保存 B 站播放器窗口位置和尺寸失败：%v", err)
	}
}

func (s *BilibiliWebViewService) saveWindowBounds(x, y, width, height int) error {
	if s == nil || s.configManager == nil {
		return errors.New("B 站播放器窗口配置管理器不可用")
	}
	if width < 800 || height < 560 {
		return errors.New("B 站播放器窗口尺寸无效")
	}
	value, err := config.LoadTyped[config.BilibiliConfig](s.configManager, "bilibili.json", func(value config.BilibiliConfig) error { return value.Validate() })
	if err != nil {
		return err
	}
	value.VideoWindowX = x
	value.VideoWindowY = y
	value.VideoWindowWidth = width
	value.VideoWindowHeight = height
	value.VideoWindowBoundsSaved = true
	return config.SaveTyped(s.configManager, "bilibili.json", value, func(value config.BilibiliConfig) error { return value.Validate() })
}

func (s *BilibiliWebViewService) handleWindowClosing(window *application.WebviewWindow) {
	if s != nil {
		s.mu.Lock()
		if s.saveBoundsTimer != nil {
			s.saveBoundsTimer.Stop()
			s.saveBoundsTimer = nil
		}
		s.mu.Unlock()
	}
	s.persistWindowBounds(window)
	s.mu.Lock()
	if s.window != window {
		s.mu.Unlock()
		return
	}
	s.window = nil
	s.runtimeReady = false
	s.pendingVideoURL = ""
	s.playbackState = BilibiliWebViewPlaybackState{}
	shouldResume := s.resumeMusic
	s.resumeMusic = false
	handler := s.playbackStateHandler
	s.mu.Unlock()

	emptyState := BilibiliWebViewPlaybackState{}
	s.emitPlaybackState(emptyState)
	if handler != nil { handler(emptyState) }
	if shouldResume && s.music != nil {
		_ = s.music.Resume()
	}
}

// HandleBilibiliWebViewRawMessage processes the narrow playback telemetry channel
// from the Bilibili WebView. It is a package function, not a bound service method.
func HandleBilibiliWebViewRawMessage(s *BilibiliWebViewService, windowName, message, origin, topOrigin string) {
	if s == nil || windowName != "bilibili-webview-player" || !isTrustedBilibiliOrigin(origin, topOrigin) || len(message) > 4096 {
		return
	}

	var envelope struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(message), &envelope) != nil {
		return
	}
	if envelope.Type == "bilibili-page-ready" {
		window := s.currentWindow()
		if window == nil {
			return
		}
		// This handshake is accepted only from the trusted Bilibili origin.
		// The local My-LiveHub bootstrap can emit the same message, but its
		// origin is rejected before reaching this branch.
		go func() {
			s.mu.RLock()
			isCurrent := s.window == window
			s.mu.RUnlock()
			if !isCurrent {
				return
			}
			window.Show()
			window.Focus()
			window.ExecJS(bilibiliPlaybackMonitorScript)
			window.ExecJS(bilibiliWebFullscreenScript)
			window.ExecJS(bilibiliReplayFromStartScript)
		}()
		return
	}

	state, ok := parseBilibiliPlayerState(message)
	if !ok {
		return
	}

	s.mu.Lock()
	if s.window == nil {
		s.mu.Unlock()
		return
	}
	state.IsOpen = true
	s.playbackState = state
	handler := s.playbackStateHandler
	s.mu.Unlock()
	s.emitPlaybackState(state)
	if handler != nil { handler(state) }
}

func isTrustedBilibiliOrigin(origin, topOrigin string) bool {
	if !isBilibiliOrigin(origin) {
		return false
	}
	return topOrigin == "" || isBilibiliOrigin(topOrigin)
}

func isBilibiliOrigin(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil && parsed.Scheme == "https" &&
		strings.EqualFold(parsed.Hostname(), "www.bilibili.com") && parsed.Port() == ""
}

func parseBilibiliPlayerState(message string) (BilibiliWebViewPlaybackState, bool) {
	var payload struct {
		Type                string  `json:"type"`
		BVID                string  `json:"bvid"`
		Title               string  `json:"title"`
		CurrentTimeSeconds  float64 `json:"current_time_seconds"`
		DurationSeconds     float64 `json:"duration_seconds"`
		Paused              bool    `json:"paused"`
		Ended               bool    `json:"ended"`
	}
	if json.Unmarshal([]byte(message), &payload) != nil || payload.Type != "bilibili-player-state" {
		return BilibiliWebViewPlaybackState{}, false
	}
	if math.IsNaN(payload.CurrentTimeSeconds) || math.IsInf(payload.CurrentTimeSeconds, 0) ||
		math.IsNaN(payload.DurationSeconds) || math.IsInf(payload.DurationSeconds, 0) ||
		payload.CurrentTimeSeconds < 0 || payload.DurationSeconds < 0 {
		return BilibiliWebViewPlaybackState{}, false
	}

	position := payload.CurrentTimeSeconds
	duration := payload.DurationSeconds
	if duration > 0 && position > duration {
		position = duration
	}
	title := strings.TrimSpace(payload.Title)
	if len(title) > 240 {
		title = title[:240]
	}
	return BilibiliWebViewPlaybackState{
		BVID: strings.TrimSpace(payload.BVID),
		Title:      title,
		PositionMS: int64(math.Round(position * 1000)),
		DurationMS: int64(math.Round(duration * 1000)),
		IsPlaying:  !payload.Paused && !payload.Ended,
		IsPaused:   payload.Paused,
		IsEnded:    payload.Ended,
	}, true
}

func (s *BilibiliWebViewService) emitPlaybackState(state BilibiliWebViewPlaybackState) {
	if s == nil {
		return
	}
	s.mu.RLock()
	app := s.app
	s.mu.RUnlock()
	if app == nil {
		return
	}
	if mainWindow, ok := app.Window.GetByName("main-window"); ok {
		mainWindow.EmitEvent("bilibili-player-state", state)
	}
}

const bilibiliPageReadyHandshakeScript = `(() => {
  try {
    const host = (location.hostname || '').toLowerCase();
    const match = location.pathname.match(/\/(BV[0-9A-Za-z]{10})(?:\/|$)/);
    if (host === 'www.bilibili.com' && match) {
      window.chrome?.webview?.postMessage(JSON.stringify({
        type: 'bilibili-page-ready',
        bvid: match[1]
      }));
    }
  } catch (_) {}
})();`

const bilibiliPlaybackMonitorScript = `(() => {
  const marker = '__myLiveHubBilibiliPlaybackMonitor';
  if (window[marker]) return;
  window[marker] = true;

  let activeVideo = null;
  let lastSentAt = 0;
  let lastPayload = '';

  const send = (force = false) => {
    const now = Date.now();
    if (!force && now - lastSentAt < 900) return;

    const video = document.querySelector('video');
    const titleNode = document.querySelector('.video-title, h1');
    let title = titleNode?.textContent?.trim() || '';
    if (!title) title = (document.title || '').replace(/\\s*[-_|]\\s*哔哩哔哩.*$/, '').trim();

    const payload = JSON.stringify({
      type: 'bilibili-player-state',
      bvid: (location.pathname.match(/\/(BV[0-9A-Za-z]{10})/) || [])[1] || '',
      title,
      current_time_seconds: video && Number.isFinite(video.currentTime) ? video.currentTime : 0,
      duration_seconds: video && Number.isFinite(video.duration) ? video.duration : 0,
      paused: !video || video.paused,
      ended: !!(video && video.ended)
    });
    if (payload === lastPayload) return;
    lastPayload = payload;
    lastSentAt = now;
    try {
      window.chrome?.webview?.postMessage(payload);
    } catch (_) {}
  };

  const bindVideo = () => {
    const video = document.querySelector('video');
    if (video && video !== activeVideo) {
      activeVideo = video;
      ['play', 'pause', 'ended', 'loadedmetadata', 'durationchange', 'timeupdate', 'seeking', 'seeked'].forEach((name) => {
        video.addEventListener(name, () => send(name !== 'timeupdate'));
      });
      send(true);
    }
    send(false);
  };

  const start = () => {
    if (document.documentElement) {
      new MutationObserver(bindVideo).observe(document.documentElement, { childList: true, subtree: true });
    }
    bindVideo();
    window.setInterval(bindVideo, 500);
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
})();`

const bilibiliWebFullscreenScript = `(() => {
  const deadline = Date.now() + 15000;
  const isVisible = (element) => {
    if (!element) return false;
    const style = window.getComputedStyle(element);
    return style.display !== 'none' && style.visibility !== 'hidden' &&
      element.getClientRects().length > 0;
  };
  const attempt = () => {
    const player = document.querySelector('.bpx-player-container, .bilibili-player');
    if (!player) return false;
    const button = player.querySelector(
      '.bpx-player-ctrl-web, .bilibili-player-video-btn-web-fullscreen'
    );
    if (!button) return false;

    const leave = button.querySelector('.bpx-player-ctrl-web-leave');
    if (isVisible(leave)) return true; // Already in Bilibili web fullscreen.

    const enter = button.querySelector('.bpx-player-ctrl-web-enter');
    if (isVisible(enter)) {
      button.click();
      return true;
    }

    const label = [
      button.innerText || '',
      button.getAttribute('aria-label') || '',
      button.getAttribute('title') || '',
      button.getAttribute('data-title') || ''
    ].join(' ');
    if (/网页全屏/.test(label) && !/退出|取消/.test(label)) {
      button.click();
      return true;
    }
    return false;
  };

  if (attempt()) return;
  const timer = window.setInterval(() => {
    if (attempt() || Date.now() >= deadline) window.clearInterval(timer);
  }, 400);
})();`

const bilibiliReplayFromStartScript = `(() => {
  const deadline = Date.now() + 15000;
  const attempt = () => {
    const video = document.querySelector('video');
    if (!video) return false;

    const restart = () => {
      try {
        if (video.readyState < 1 || !Number.isFinite(video.duration)) {
          video.addEventListener('loadedmetadata', restart, { once: true });
          return;
        }
        video.currentTime = 0;
        const playPromise = video.play();
        if (playPromise && typeof playPromise.catch === 'function') {
          playPromise.catch(() => {});
        }
      } catch (_) {}
    };

    restart();
    return true;
  };

  if (attempt()) return;
  const timer = window.setInterval(() => {
    if (attempt() || Date.now() >= deadline) window.clearInterval(timer);
  }, 300);
})();`
