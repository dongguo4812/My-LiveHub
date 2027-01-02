package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/tft"
	"github.com/dongguo4812/My-LiveHub/app/internal/music"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const layoutConfigName = "layouts.json"

type LayoutConfig struct {
	Scenes []LayoutScene `json:"scenes"`
}

type LayoutScene struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	Background string        `json:"background"`
	Layers     []LayoutLayer `json:"layers"`
}

type LayoutLayer struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	ZIndex   int     `json:"z_index"`
	Visible  bool    `json:"visible"`
	Opacity  float64 `json:"opacity"`
	Text     string  `json:"text,omitempty"`
	URL      string  `json:"url,omitempty"`
	Color    string  `json:"color,omitempty"`
	FontSize int     `json:"font_size,omitempty"`
	ContentScale int `json:"content_scale,omitempty"`
	QueueDisplayCount int `json:"queue_display_count,omitempty"`
	Live2DScale float64 `json:"live2d_scale,omitempty"`
	Live2DX float64 `json:"live2d_x,omitempty"`
	Live2DY float64 `json:"live2d_y,omitempty"`
	EmoticonSize float64 `json:"emoticon_size,omitempty"`
	EmoticonSpeed float64 `json:"emoticon_speed,omitempty"`
	EmoticonDrift float64 `json:"emoticon_drift,omitempty"`
	EmoticonMaxCount int `json:"emoticon_max_count,omitempty"`
	GiftDisplayDuration int `json:"gift_display_duration,omitempty"`
	SuperChatDisplayDuration int `json:"super_chat_display_duration,omitempty"`
	RequestNoticeDisplayDuration int `json:"request_notice_display_duration,omitempty"`
}

type sceneVideoProvider interface {
	GetSnapshot() VideoQueueSnapshot
}

type sceneLive2DProvider interface {
	GetSettings() config.Live2DConfig
	ListModels() ([]Live2DModel, error)
	IsEnabled() bool
}

type sceneTFTProvider interface {
	GetHealth() tft.TFTHealthSnapshot
	Config() config.TFTConfig
	GetHistorySnapshot(mode string) (tft.TFTHistorySnapshot, error)
	GetRankIcon(tier string) ([]byte, bool)
}

type sceneMusicProvider interface {
	GetPlaybackStatus() (music.PlaybackSnapshot, error)
	GetQueue() music.QueueSnapshot
	GetConfig() config.MusicConfig
	GetLyrics(music.Track) (string, error)
}

type SceneService struct {
	music sceneMusicProvider
	video sceneVideoProvider
	live2d sceneLive2DProvider
	tft sceneTFTProvider
	mu       sync.RWMutex
	manager  *config.Manager
	events   *eventstream.Buffer
	notices  *RequestNoticeBroker
	musicPlaybackSubscribers map[uint64]chan music.PlaybackSnapshot
	musicPlaybackSubscriberID uint64
	server   *http.Server
	listener net.Listener
	baseURL  string
	mouthOpen float64
	mouthSubscribers map[uint64]chan float64
	mouthSubscriberID uint64
	logger logging.Logger
}

func (s *SceneService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "scene")
}

func ConfigureSceneServiceLogger(s *SceneService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *SceneService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "scene") }
	logger.Info(fmt.Sprintf(format, args...))
}

func NewSceneService(manager *config.Manager, events *eventstream.Buffer, assets http.Handler, musicProvider sceneMusicProvider, videoProvider sceneVideoProvider, live2dProvider sceneLive2DProvider) (*SceneService, error) {
	if manager == nil || events == nil || assets == nil {
		return nil, errors.New("scene service requires config, event buffer and asset handler")
	}
	if _, err := config.LoadTyped[LayoutConfig](manager, layoutConfigName, validateLayoutConfig); err != nil {
		return nil, fmt.Errorf("load layout configuration: %w", err)
	}
	service := &SceneService{manager: manager, events: events, music: musicProvider, video: videoProvider, live2d: live2dProvider}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/scenes/", service.handleScene)
	mux.HandleFunc("/api/tft/status", service.handleTFTStatus)
	mux.HandleFunc("/api/tft/overlay", service.handleTFTOverlay)
	mux.HandleFunc("/api/tft/augments", service.handleTFTAugments)
	mux.HandleFunc("/api/tft/rank-icon", service.handleTFTRankIcon)
	mux.HandleFunc("/api/music", service.handleMusic)
	mux.HandleFunc("/api/music/stream", service.handleMusicPlaybackStream)
	mux.HandleFunc("/api/music/queue", service.handleMusicQueue)
	mux.HandleFunc("/api/video/queue", service.handleVideoQueue)
	mux.HandleFunc("/api/live2d", service.handleLive2D)
	mux.HandleFunc("/api/live2d/mouth", service.handleLive2DMouth)
	mux.HandleFunc("/api/live2d/mouth/stream", service.handleLive2DMouthStream)
	mux.HandleFunc("/api/music/config", service.handleMusicConfig)
	mux.HandleFunc("/api/music/lyrics", service.handleMusicLyrics)
	mux.HandleFunc("/api/events", service.handleEvents)
	mux.HandleFunc("/api/events/recent", service.handleRecentEvents)
	mux.HandleFunc("/api/request-notices", service.handleRequestNotices)
	mux.Handle("/", assets)
	var listener net.Listener
	var listenErr error
	for port := 18765; port <= 18775; port++ {
		listener, listenErr = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if listenErr == nil {
			break
		}
	}
	if listener == nil {
		return nil, fmt.Errorf("start browser source listener on ports 18765-18775: %w", listenErr)
	}
	service.listener = listener
	service.baseURL = "http://" + listener.Addr().String()
	service.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := service.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// The browser source is local-only; the application surfaces an empty URL if it stops.
			service.mu.Lock()
			service.baseURL = ""
			service.mu.Unlock()
		}
	}()
	return service, nil
}


func defaultLayoutConfig() LayoutConfig {
	return LayoutConfig{Scenes: []LayoutScene{{
		ID: "main", Name: "主场景", Width: 1920, Height: 1080, Background: "transparent",
		Layers: []LayoutLayer{
			{ID: "welcome", Type: "text", Name: "标题文字", X: 80, Y: 70, Width: 600, Height: 90, ZIndex: 1, Visible: true, Opacity: 1, Text: "欢迎来到直播间", Color: "#ffffff", FontSize: 48},
			{ID: "clock", Type: "clock", Name: "时钟", X: 1640, Y: 70, Width: 220, Height: 60, ZIndex: 2, Visible: true, Opacity: 1, Color: "#ffffff", FontSize: 32},
			{ID: "danmaku", Type: "danmaku", Name: "实时弹幕", X: 80, Y: 760, Width: 900, Height: 250, ZIndex: 3, Visible: true, Opacity: 1, Color: "#ffffff", FontSize: 26},
		},
	}}}
}

func validateLayoutConfig(value LayoutConfig) error {
	if len(value.Scenes) == 0 {
		return errors.New("至少需要保留一个场景")
	}
	seen := make(map[string]bool)
	for _, scene := range value.Scenes {
		if strings.TrimSpace(scene.ID) == "" || strings.TrimSpace(scene.Name) == "" {
			return errors.New("场景 ID 和名称不能为空")
		}
		if seen[scene.ID] {
			return fmt.Errorf("场景 ID 重复：%s", scene.ID)
		}
		seen[scene.ID] = true
		if scene.Width < 320 || scene.Width > 7680 || scene.Height < 180 || scene.Height > 4320 {
			return fmt.Errorf("场景 %q 的画布尺寸无效", scene.Name)
		}
		layerIDs := make(map[string]bool)
		for _, layer := range scene.Layers {
			if layer.ID == "" || layerIDs[layer.ID] {
				return fmt.Errorf("场景 %q 存在空或重复的图层 ID", scene.Name)
			}
			layerIDs[layer.ID] = true
			switch layer.Type {
			case "text", "image", "clock", "danmaku", "gift", "super_chat", "music", "music_queue", "video_queue", "music_prompt", "live2d", "emoticon", "lol_hex_display", "lol_hex_bar", "tft_bar", "tft_augment_display", "request_notice":
			default:
				return fmt.Errorf("不支持的图层类型：%s", layer.Type)
			}
			if layer.Width < 0 || layer.Height < 0 || layer.Opacity < 0 || layer.Opacity > 1 {
				return fmt.Errorf("图层 %q 的尺寸或透明度无效", layer.Name)
			}
			if (layer.Type == "music_queue" || layer.Type == "video_queue") && layer.QueueDisplayCount != 0 && (layer.QueueDisplayCount < 1 || layer.QueueDisplayCount > 1000) {
				return fmt.Errorf("图层 %q 的待播显示数量必须在 1 到 1000 之间", layer.Name)
			}
			if layer.Type == "gift" && layer.GiftDisplayDuration != 0 && (layer.GiftDisplayDuration < 1 || layer.GiftDisplayDuration > 120) {
				return fmt.Errorf("图层 %q 的礼物显示时间必须在 1 到 120 秒之间", layer.Name)
			}
			if layer.Type == "super_chat" && layer.SuperChatDisplayDuration != 0 && (layer.SuperChatDisplayDuration < 1 || layer.SuperChatDisplayDuration > 120) {
				return fmt.Errorf("图层 %q 的 SC 显示时间必须在 1 到 120 秒之间", layer.Name)
			}
			if layer.Type == "request_notice" && layer.RequestNoticeDisplayDuration != 0 && (layer.RequestNoticeDisplayDuration < 1 || layer.RequestNoticeDisplayDuration > 120) {
				return fmt.Errorf("图层 %q 的点播结果通知显示时间必须在 1 到 120 秒之间", layer.Name)
			}
		}
	}
	return nil
}

func (s *SceneService) load() (LayoutConfig, error) {
	return config.LoadTyped[LayoutConfig](s.manager, layoutConfigName, validateLayoutConfig)
}

func (s *SceneService) GetScenes() ([]LayoutScene, error) {
	value, err := s.load()
	if err != nil {
		return nil, err
	}
	return value.Scenes, nil
}

func (s *SceneService) SaveScene(scene LayoutScene) (LayoutScene, error) {
	s.logf("[场景编辑] 用户操作：保存场景 id=%s name=%q layers=%d", scene.ID, scene.Name, len(scene.Layers))
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.load()
	if err != nil {
		return LayoutScene{}, err
	}
	found := false
	for i := range value.Scenes {
		if value.Scenes[i].ID == scene.ID {
			value.Scenes[i] = scene
			found = true
			break
		}
	}
	if !found {
		value.Scenes = append(value.Scenes, scene)
	}
	if err := validateLayoutConfig(value); err != nil {
		return LayoutScene{}, err
	}
	if err := config.SaveTyped(s.manager, layoutConfigName, value, validateLayoutConfig); err != nil {
		return LayoutScene{}, err
	}
	return scene, nil
}

func (s *SceneService) DeleteScene(id string) error {
	s.logf("[场景编辑] 用户操作：删除场景 id=%s", id)
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.load()
	if err != nil {
		return err
	}
	if len(value.Scenes) <= 1 {
		return errors.New("至少保留一个场景")
	}
	result := value.Scenes[:0]
	for _, scene := range value.Scenes {
		if scene.ID != id {
			result = append(result, scene)
		}
	}
	if len(result) == len(value.Scenes) {
		return errors.New("场景不存在")
	}
	value.Scenes = result
	return config.SaveTyped(s.manager, layoutConfigName, value, validateLayoutConfig)
}

func (s *SceneService) GetBrowserSourceURL(id string) (string, error) {
	if _, err := s.findScene(id); err != nil {
		return "", err
	}
	s.mu.RLock()
	base := s.baseURL
	s.mu.RUnlock()
	if base == "" {
		return "", errors.New("浏览器源服务未运行")
	}
	return base + "/#/scene/" + id, nil
}

func (s *SceneService) findScene(id string) (LayoutScene, error) {
	scenes, err := s.GetScenes()
	if err != nil {
		return LayoutScene{}, err
	}
	for _, scene := range scenes {
		if scene.ID == id {
			return scene, nil
		}
	}
	return LayoutScene{}, errors.New("场景不存在")
}


// SetTFTProvider connects the TFT read-only browser overlay to the module service.
func AttachTFTDisplayProvider(s *SceneService, provider *tft.TFTService) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.tft = provider
	s.mu.Unlock()
}

// GetTFTBrowserSourceURL returns the local-only OBS browser source URL.
func (s *SceneService) GetTFTBrowserSourceURL() (string, error) {
	if s == nil {
		return "", errors.New("TFT 浏览器源服务不可用")
	}
	s.mu.RLock()
	base, provider := s.baseURL, s.tft
	s.mu.RUnlock()
	if provider == nil {
		return "", errors.New("TFT 展示数据服务尚未初始化")
	}
	if base == "" {
		return "", errors.New("浏览器源服务未运行")
	}
	return base + "/#/tft/overlay", nil
}

// GetTFTAugmentBrowserSourceURL returns the local-only TFT augment display URL.
func (s *SceneService) GetTFTAugmentBrowserSourceURL() (string, error) {
	if s == nil {
		return "", errors.New("TFT 海克斯展示服务不可用")
	}
	s.mu.RLock()
	base, provider := s.baseURL, s.tft
	s.mu.RUnlock()
	if provider == nil {
		return "", errors.New("TFT 展示数据服务尚未初始化")
	}
	if base == "" {
		return "", errors.New("浏览器源服务未运行")
	}
	return base + "/#/tft/augment-overlay", nil
}

func (s *SceneService) handleTFTStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	provider := s.tft
	s.mu.RUnlock()
	running := provider != nil && provider.GetHealth().Status == "ready"
	writeSceneJSON(w, map[string]bool{"running": running})
}

func (s *SceneService) handleTFTAugments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	provider := s.tft
	s.mu.RUnlock()
	if provider == nil {
		http.Error(w, "TFT display provider unavailable", http.StatusServiceUnavailable)
		return
	}
	recognitionProvider, ok := provider.(interface {
		GetRecognitionHistory() ([]tft.TFTAugmentRecognition, error)
	})
	if !ok {
		http.Error(w, "TFT recognition display provider unavailable", http.StatusServiceUnavailable)
		return
	}
	records, err := recognitionProvider.GetRecognitionHistory()
	if err != nil {
		http.Error(w, "读取 TFT 海克斯展示数据失败："+err.Error(), http.StatusServiceUnavailable)
		return
	}
	if records == nil {
		records = []tft.TFTAugmentRecognition{}
	}
	writeSceneJSON(w, map[string]any{"records": records})
}

func (s *SceneService) handleTFTOverlay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	provider := s.tft
	s.mu.RUnlock()
	if provider == nil {
		http.Error(w, "TFT display provider unavailable", http.StatusServiceUnavailable)
		return
	}
	cfg := provider.Config()
	if err := cfg.Validate(); err != nil {
		http.Error(w, "invalid TFT display configuration", http.StatusServiceUnavailable)
		return
	}
	snapshot, err := provider.GetHistorySnapshot(cfg.RankedMode)
	if err != nil {
		http.Error(w, "读取 TFT 展示数据失败："+err.Error(), http.StatusServiceUnavailable)
		return
	}
	// The scene overlay always shows the latest 15 matches, independently of
	// the TFT page's configurable history display count.
	snapshot.Batch = tft.BuildTFTBatchSummary(snapshot.Matches, snapshot.Batch.ManualBoundaryMS, 15, cfg.BatchGapMin)
	accountID := ""
	if identityProvider, ok := provider.(interface { GetAccountIdentity() (string, error) }); ok {
		accountID, _ = identityProvider.GetAccountIdentity()
	}
	writeSceneJSON(w, map[string]any{
		"mode": cfg.RankedMode,
		"max_games": 15,
		"account_id": accountID,
		"history": snapshot,
	})
}

func (s *SceneService) handleTFTRankIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	provider := s.tft
	s.mu.RUnlock()
	if provider == nil {
		http.Error(w, "TFT display provider unavailable", http.StatusServiceUnavailable)
		return
	}
	tier := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tier")))
	data, ok := provider.GetRankIcon(tier)
	if !ok || len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *SceneService) handleMusic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.music == nil {
		http.Error(w, "music service unavailable", http.StatusServiceUnavailable)
		return
	}
	snapshot, err := s.music.GetPlaybackStatus()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeSceneJSON(w, snapshot)
}

// PublishMusicPlaybackSnapshot broadcasts the latest authoritative playback state
// to connected scene renderers. Each subscriber keeps only the newest snapshot.
func (s *SceneService) PublishMusicPlaybackSnapshot(snapshot music.PlaybackSnapshot) {
	if s == nil { return }
	s.mu.Lock()
	for _, channel := range s.musicPlaybackSubscribers {
		select { case channel <- snapshot: default:
			select { case <-channel: default: }
			select { case channel <- snapshot: default: }
		}
	}
	s.mu.Unlock()
}

func (s *SceneService) subscribeMusicPlayback() (<-chan music.PlaybackSnapshot, func()) {
	channel := make(chan music.PlaybackSnapshot, 1)
	s.mu.Lock()
	if s.musicPlaybackSubscribers == nil { s.musicPlaybackSubscribers = make(map[uint64]chan music.PlaybackSnapshot) }
	s.musicPlaybackSubscriberID++
	id := s.musicPlaybackSubscriberID
	s.musicPlaybackSubscribers[id] = channel
	s.mu.Unlock()
	return channel, func() {
		s.mu.Lock()
		delete(s.musicPlaybackSubscribers, id)
		s.mu.Unlock()
	}
}

func (s *SceneService) handleMusicPlaybackStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.music == nil {
		http.Error(w, "music service unavailable", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	channel, cancel := s.subscribeMusicPlayback()
	defer cancel()
	initial, err := s.music.GetPlaybackStatus()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	writeSnapshot := func(snapshot music.PlaybackSnapshot) bool {
		data, marshalErr := json.Marshal(snapshot)
		if marshalErr != nil { return true }
		if _, writeErr := fmt.Fprintf(w, "data: %s\n\n", data); writeErr != nil { return false }
		flusher.Flush()
		return true
	}
	if !writeSnapshot(initial) { return }
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case snapshot := <-channel:
			if !writeSnapshot(snapshot) { return }
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil { return }
			flusher.Flush()
		}
	}
}

func (s *SceneService) handleMusicConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.music == nil {
		http.Error(w, "music service unavailable", http.StatusServiceUnavailable)
		return
	}
	value := s.music.GetConfig()
	writeSceneJSON(w, map[string]any{
		"enabled": value.Enabled,
		"command_enabled": value.CommandEnabled,
		"command_prefix": value.CommandPrefix,
		"skip_command_enabled": value.SkipCommandEnabled,
		"skip_command": value.SkipCommand,
		"require_fan_medal": value.RequireFanMedal,
		"fan_medal_level": value.FanMedalLevel,
	})
}

func (s *SceneService) handleMusicQueue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.music == nil {
		http.Error(w, "music service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeSceneJSON(w, s.music.GetQueue())
}

func (s *SceneService) handleLive2D(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.live2d == nil {
		http.Error(w, "Live2D service unavailable", http.StatusServiceUnavailable)
		return
	}
	settings := s.live2d.GetSettings()
	models, err := s.live2d.ListModels()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	modelID := settings.DefaultModelMOC3
	scale, offsetX, offsetY := settings.ModelScaleMOC3, settings.ModelOffsetXMOC3, settings.ModelOffsetYMOC3
	if settings.RuntimeVersion == "moc2" {
		modelID = settings.DefaultModelMOC2
		scale, offsetX, offsetY = settings.ModelScaleMOC2, settings.ModelOffsetXMOC2, settings.ModelOffsetYMOC2
	}
	modelURL := ""
	for _, model := range models {
		if model.Format == settings.RuntimeVersion && model.ID == modelID {
			modelURL = model.ModelURL
			break
		}
	}
	writeSceneJSON(w, map[string]any{
		"enabled": settings.Enabled && s.live2d.IsEnabled(),
		"runtime_version": settings.RuntimeVersion,
		"model_id": modelID,
		"model_url": modelURL,
		"model_scale": scale,
		"model_offset_x": offsetX,
		"model_offset_y": offsetY,
	})
}

var live2DMouthWebSocketUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		parsed, err := url.Parse(origin)
		if err != nil {
			return false
		}
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "wails" {
			return false
		}
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	},
}

// publishMouthOpen stores only the latest value and coalesces pending updates
// for each browser-source subscriber.
func (s *SceneService) publishMouthOpen(value float64) {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	s.mu.Lock()
	s.mouthOpen = value
	for _, channel := range s.mouthSubscribers {
		select {
		case channel <- value:
		default:
			select {
			case <-channel:
			default:
			}
			select {
			case channel <- value:
			default:
			}
		}
	}
	s.mu.Unlock()
}

func (s *SceneService) handleLive2DMouthStream(w http.ResponseWriter, r *http.Request) {
	connection, err := live2DMouthWebSocketUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer connection.Close()
	connection.SetReadLimit(1024)

	if r.URL.Query().Get("role") == "source" {
		for {
			var payload struct {
				Value float64 `json:"value"`
			}
			if err := connection.ReadJSON(&payload); err != nil {
				return
			}
			s.publishMouthOpen(payload.Value)
		}
	}

	channel := make(chan float64, 1)
	s.mu.Lock()
	s.mouthSubscriberID++
	id := s.mouthSubscriberID
	if s.mouthSubscribers == nil {
		s.mouthSubscribers = make(map[uint64]chan float64)
	}
	s.mouthSubscribers[id] = channel
	initial := s.mouthOpen
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.mouthSubscribers, id)
		s.mu.Unlock()
	}()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_ = connection.SetReadDeadline(time.Now().Add(60 * time.Second))
		connection.SetPongHandler(func(string) error {
			return connection.SetReadDeadline(time.Now().Add(60 * time.Second))
		})
		for {
			if _, _, err := connection.ReadMessage(); err != nil {
				return
			}
		}
	}()
	if err := connection.WriteJSON(map[string]float64{"value": initial}); err != nil {
		return
	}
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-readDone:
			return
		case value := <-channel:
			if err := connection.WriteJSON(map[string]float64{"value": value}); err != nil {
				return
			}
		case <-keepAlive.C:
			if err := connection.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (s *SceneService) handleLive2DMouth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if s.live2d == nil || !s.live2d.IsEnabled() {
			writeSceneJSON(w, map[string]float64{"value": 0})
			return
		}
		s.mu.RLock()
		value := s.mouthOpen
		s.mu.RUnlock()
		writeSceneJSON(w, map[string]float64{"value": value})
	case http.MethodPost:
		if s.live2d == nil || !s.live2d.IsEnabled() {
			s.mu.Lock()
			s.mouthOpen = 0
			s.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var payload struct { Value float64 `json:"value"` }
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "invalid mouth value", http.StatusBadRequest)
			return
		}
		if payload.Value < 0 { payload.Value = 0 }
		if payload.Value > 1 { payload.Value = 1 }
		s.publishMouthOpen(payload.Value)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *SceneService) handleVideoQueue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	provider := s.video
	s.mu.RUnlock()
	if provider == nil {
		http.Error(w, "video service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeSceneJSON(w, provider.GetSnapshot())
}

func (s *SceneService) handleMusicLyrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.music == nil {
		http.Error(w, "music service unavailable", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var track music.Track
	if err := json.NewDecoder(r.Body).Decode(&track); err != nil {
		http.Error(w, "invalid music track", http.StatusBadRequest)
		return
	}
	var lyrics string
	var err error
	if provider, ok := s.music.(interface { GetLyricsWithContext(context.Context, music.Track) (string, error) }); ok {
		lyrics, err = provider.GetLyricsWithContext(r.Context(), track)
	} else {
		lyrics, err = s.music.GetLyrics(track)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeSceneJSON(w, map[string]string{"lyrics": lyrics})
}

func (s *SceneService) handleScene(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/scenes/")
	scene, err := s.findScene(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeSceneJSON(w, scene)
}

func writeSceneJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func (s *SceneService) SetRequestNoticeBroker(broker *RequestNoticeBroker) {
	if s == nil { return }
	s.mu.Lock()
	s.notices = broker
	s.mu.Unlock()
}

func (s *SceneService) handleRequestNotices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	broker := s.notices
	s.mu.RUnlock()
	if broker == nil {
		http.Error(w, "request notice service unavailable", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	channel, cancel := broker.subscribe()
	defer cancel()
	flusher.Flush()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case notice := <-channel:
			data, err := json.Marshal(notice)
			if err != nil { continue }
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

func (s *SceneService) handleRecentEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeSceneJSON(w, s.events.Snapshot())
}

func (s *SceneService) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	channel := make(chan eventstream.Event, 32)
	cancel := s.events.Subscribe(func(event eventstream.Event) {
		select {
		case channel <- event:
		default:
		}
	})
	defer cancel()
	flusher.Flush()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-channel:
			data, err := json.Marshal(event)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %s\ndata: %s\n\n", strconv.FormatUint(event.ID, 10), data)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

func (s *SceneService) Shutdown() error {
	if s == nil || s.server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.server.Shutdown(ctx)
}
