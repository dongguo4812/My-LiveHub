package desktop

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
)

type bilibiliVideoInfoResolver interface {
	GetVideoInfo(context.Context, string) (string, int, error)
}

type VideoQueueItem struct {
	ID uint64 `json:"id"`
	BVID string `json:"bvid"`
	Title string `json:"title"`
	DurationSeconds int `json:"duration_seconds"`
	Requester string `json:"requester"`
	UserID int `json:"user_id"`
	AddedAt int64 `json:"added_at"`
}

type VideoQueueSnapshot struct {
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
	Current *VideoQueueItem `json:"current,omitempty"`
	Items []VideoQueueItem `json:"items"`
	QueueCount int `json:"queue_count"`
	Playback BilibiliWebViewPlaybackState `json:"playback"`
}

type VideoQueueService struct {
	mu sync.Mutex
	playerMu sync.Mutex
	manager *config.Manager
	settings config.BilibiliConfig
	resolver bilibiliVideoInfoResolver
	webview *BilibiliWebViewService
	events *eventstream.Buffer
	unsubscribe func()
	queue []VideoQueueItem
	current *VideoQueueItem
	lastRequest map[string]time.Time
	pending map[string]bool
	nextID uint64
	active bool
	generation uint64
	fanMedalAuthorizer *platform.FanMedalAuthorizer
	notices *RequestNoticeBroker
	snapshotEmitter func(VideoQueueSnapshot)
	logger logging.Logger
}

func (s *VideoQueueService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "video")
}

func ConfigureVideoQueueServiceLogger(s *VideoQueueService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *VideoQueueService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "video") }
	logger.Info(fmt.Sprintf(format, args...))
}
func (s *VideoQueueService) warnf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "video") }
	logger.Warn(fmt.Sprintf(format, args...))
}
func (s *VideoQueueService) errorf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "video") }
	logger.Error(fmt.Sprintf(format, args...))
}

var videoRequestBVPattern = regexp.MustCompile(`(?i)BV[0-9A-Za-z]{10}`)

func NewVideoQueueService(manager *config.Manager, settings config.BilibiliConfig, resolver bilibiliVideoInfoResolver, webview *BilibiliWebViewService, eventBuffer *eventstream.Buffer) (*VideoQueueService, error) {
	if manager == nil || resolver == nil || webview == nil || eventBuffer == nil {
		return nil, errors.New("视频点播队列依赖未初始化")
	}
	if strings.TrimSpace(settings.VideoRequestPrefix) == "" { settings.VideoRequestPrefix = "点播" }
	if strings.TrimSpace(settings.VideoSkipCommand) == "" { settings.VideoSkipCommand = "下一个" }
	s := &VideoQueueService{manager:manager, settings:settings, resolver:resolver, webview:webview,
		events:eventBuffer, lastRequest:make(map[string]time.Time), pending:make(map[string]bool), queue:make([]VideoQueueItem,0)}
	// Keep a lightweight command listener alive while the optional video module
	// is stopped, so moderators receive an explicit "feature disabled" result.
	s.unsubscribe = eventBuffer.Subscribe(s.handleEvent)
	return s, nil
}


// Start enables event handling and playback telemetry. It is safe to call again after Stop.
func (s *VideoQueueService) Start() error {
	s.logf("[视频点播] 模块启动请求")
	if s == nil { return errors.New("视频点播队列服务不可用") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active { return nil }
	s.generation++
	if s.unsubscribe == nil { s.unsubscribe = s.events.Subscribe(s.handleEvent) }
	s.webview.setPlaybackStateHandler(s.handlePlaybackState)
	s.active = true
	go s.emitSnapshot()
	return nil
}

// Stop disables event handling and clears the active request queue while keeping the service restartable.
func (s *VideoQueueService) Stop() error {
	s.logf("[视频点播] 模块停止请求")
	if s == nil { return nil }
	s.mu.Lock()
	wasActive := s.active
	s.active = false
	s.generation++
	s.queue = make([]VideoQueueItem, 0)
	s.current = nil
	s.pending = make(map[string]bool)
	// Keep the event subscription alive while stopped: handleEvent filters
	// ordinary requests but can still report that the video module is disabled.
	s.mu.Unlock()
	s.webview.setPlaybackStateHandler(nil)
	s.emitSnapshot()
	if wasActive {
		// Wait for an in-flight OpenVideo call so it cannot reopen the player
		// after the module has been stopped.
		s.playerMu.Lock()
		s.webview.CloseWindow()
		s.playerMu.Unlock()
	}
	return nil
}

func (s *VideoQueueService) closePlayerIfActive() {
	s.playerMu.Lock()
	defer s.playerMu.Unlock()
	s.mu.Lock()
	idle := s.active && s.current == nil && len(s.queue) == 0
	s.mu.Unlock()
	if idle { s.webview.CloseWindow() }
}

func (s *VideoQueueService) SetRequestNoticeBroker(broker *RequestNoticeBroker) {
	if s == nil { return }
	s.mu.Lock()
	s.notices = broker
	s.mu.Unlock()
}

func (s *VideoQueueService) publishRequestNotice(kind, userName, itemName, reason string) {
	if s == nil { return }
	s.mu.Lock()
	broker := s.notices
	s.mu.Unlock()
	if broker != nil { broker.Publish(RequestNotice{Kind:kind, UserName:userName, ItemName:itemName, Reason:reason}) }
}

// SetFanMedalAuthorizer installs the shared platform-scoped medal engine.
// Video keeps its own module-level policy, independent from music.
func (s *VideoQueueService) SetFanMedalAuthorizer(authorizer *platform.FanMedalAuthorizer) {
	if s == nil { return }
	s.mu.Lock()
	s.fanMedalAuthorizer = authorizer
	s.mu.Unlock()
}

func videoPermission(settings config.BilibiliConfig) config.PlatformRequestPermission {
	return config.PlatformRequestPermission{RequireFanMedal: settings.VideoRequireFanMedal, FanMedalLevel: settings.VideoFanMedalLevel}
}

func (s *VideoQueueService) processVideoRequest(event eventstream.Event, bvid string, generation uint64) {
	s.logf("[视频点播] 开始处理请求 platform=%s user=%q bvid=%s moderator=%t room_owner=%t fan_medal_level=%d",
		event.PlatformID, event.UserName, bvid, event.IsModerator, event.IsRoomOwner, event.FanMedalLevel)
	privileged := event.IsModerator || event.IsRoomOwner
	s.mu.Lock()
	if !s.active || s.generation != generation { s.mu.Unlock(); return }
	requestsEnabled := s.settings.VideoRequestsEnabled
	permission := videoPermission(s.settings)
	requireMedal := permission.RequireFanMedal
	minLevel := permission.FanMedalLevel
	authorizer := s.fanMedalAuthorizer
	s.mu.Unlock()
	if !requestsEnabled {
		s.publishRequestNotice("video_request_failed", event.UserName, "", "视频点播功能未开启")
		return
	}
	if requireMedal && !event.IsRoomOwner {
		if minLevel < 1 { minLevel = 1 }
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		_, err := authorizer.Authorize(ctx, event, true, minLevel)
		cancel()
		if err != nil {
			reason := "粉丝牌权限验证失败：" + err.Error()
			s.errorf("校验视频点播用户 %q 的粉丝牌失败，已拒绝：%v", event.UserName, err)
			s.publishRequestNotice("video_request_failed", event.UserName, "", reason)
			return
		}
	}
	s.mu.Lock()
	if !s.active || s.generation != generation { s.mu.Unlock(); return }
	if !privileged {
		cooldown := time.Duration(s.settings.VideoRequestCooldownSeconds) * time.Second
		cooldownKey := videoRequestCooldownKey(event)
		if previous, ok := s.lastRequest[cooldownKey]; ok && cooldown > 0 && time.Since(previous) < cooldown {
			s.mu.Unlock()
			s.publishRequestNotice("video_request_failed", event.UserName, "", "点播冷却中，请稍后再试")
			return
		}
		s.lastRequest[cooldownKey] = time.Now()
	}
	s.mu.Unlock()
	if err := s.addVideoForGeneration(bvid, event.UserName, event.UserID, privileged, generation); err != nil {
		s.warnf("[视频点播] 请求处理失败 platform=%s user=%q bvid=%s error=%v", event.PlatformID, event.UserName, bvid, err)
		s.publishRequestNotice("video_request_failed", event.UserName, "", err.Error())
	} else {
		s.logf("[视频点播] 请求已加入队列 platform=%s user=%q bvid=%s", event.PlatformID, event.UserName, bvid)
		s.mu.Lock()
		var title string
		for _, item := range s.queue { if item.BVID == bvid { title = item.Title; break } }
		if s.current != nil && s.current.BVID == bvid { title = s.current.Title }
		s.mu.Unlock()
		s.publishRequestNotice("video_request_success", event.UserName, title, "")
	}
}

func (s *VideoQueueService) Close() { _ = s.Stop() }
