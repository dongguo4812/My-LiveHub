package tft

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
)

// TFTHealthSnapshot reports only module-owned runtime state. It deliberately
// excludes account identifiers, LCU credentials, and remote response data.
type TFTHealthSnapshot struct {
	Status               string `json:"status"`
	RankedMode           string `json:"ranked_mode"`
	DataDirectoryReady   bool   `json:"data_directory_ready"`
	CacheDirectoryReady  bool   `json:"cache_directory_ready"`
	LogDirectoryReady    bool   `json:"log_directory_ready"`
	Error                string `json:"error,omitempty"`
	LCUAvailable         bool   `json:"lcu_available"`
	LCUMessage           string `json:"lcu_message"`
	TFTProcessRunning    bool   `json:"tft_process_running"`
	TFTWindowFound       bool   `json:"tft_window_found"`
	TFTWindowTitle       string `json:"tft_window_title,omitempty"`
	TFTDetectionError    string `json:"tft_detection_error,omitempty"`
}

// TFTService owns TFT-only configuration, storage namespaces, and runtime
// cancellation. Shared LCU/OCR processes are owned by the shared manager.
type TFTService struct {
	config  config.TFTConfig
	configManager *config.Manager
	cacheDir string
	lcuService *lcu.Service
	ocrService *ocr.Service
	historyService *TFTHistoryService

	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	health      TFTHealthSnapshot
	runtimeCtx  context.Context
	cancel      context.CancelFunc
	monitorDone chan struct{}
	captureMu sync.Mutex
	captureGeneration uint64 // guarded by captureMu; invalidates OCR work across cleanup
	matchEnded bool // guarded by mu; blocks queued screenshots after a confirmed game end
	logger logging.Logger
	screenshotSelector *shared.ScreenshotSelectorService
	eventEmitter func(string, any)
	screenshotDone chan struct{}
	augmentVersionDone chan struct{}
	captureResults chan tftCaptureResult
}

// AttachEventEmitter connects TFT state changes to the native renderer without exposing a callback as a Wails binding.
func AttachEventEmitter(service *TFTService, emitter func(string, any)) {
	if service == nil { return }
	service.mu.Lock()
	service.eventEmitter = emitter
	service.mu.Unlock()
	service.emitEvent("tft:health", service.GetHealth())
}

func (s *TFTService) emitEvent(name string, data any) {
	if s == nil { return }
	s.mu.RLock()
	emitter := s.eventEmitter
	s.mu.RUnlock()
	if emitter != nil { emitter(name, data) }
}

func NewTFTService(cfg config.TFTConfig, cacheDir string) *TFTService {
	return &TFTService{
		config: cfg, cacheDir: strings.TrimSpace(cacheDir),
		captureResults: make(chan tftCaptureResult, 1),
		health: TFTHealthSnapshot{Status: "stopped", RankedMode: cfg.RankedMode},
	}
}

// NewTFTServiceWithConfigManager injects the application's shared LCU/OCR
// services and persists TFT history under the module cache root.
func NewTFTServiceWithConfigManager(cfg config.TFTConfig, cacheDir string, lcuService *lcu.Service, ocrService *ocr.Service, manager *config.Manager) *TFTService {
	service := NewTFTService(cfg, cacheDir)
	service.configManager = manager
	service.lcuService = lcuService
	service.ocrService = ocrService
	service.historyService = NewTFTHistoryService(lcuService, filepath.Join(service.cacheDir, "history"))
	return service
}

 // SetLogger routes TFT diagnostics to the shared application log file.
func (s *TFTService) SetScreenshotSelector(selector *shared.ScreenshotSelectorService) {
	if s == nil { return }
	s.mu.Lock()
	s.screenshotSelector = selector
	s.mu.Unlock()
}

func (s *TFTService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logger
}

func ConfigureLogger(s *TFTService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *TFTService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "tft") }
	logger.Info(fmt.Sprintf(format, args...))
}

func (s *TFTService) pollingLogf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "tft") }
	logger.Polling().Info(fmt.Sprintf(format, args...))
}

func (s *TFTService) warnf(message string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "tft") }
	logger.Warn(message, args...)
}

func (s *TFTService) requestLCU(ctx context.Context, path string) (lcu.HTTPResult, error) {
	if s == nil || s.lcuService == nil {
		return lcu.HTTPResult{}, errors.New("共享 LCU 服务不可用")
	}
	return s.lcuService.Get(ctx, path)
}

func (s *TFTService) recognizeImage(ctx context.Context, imagePath string) (ocr.Result, error) {
	if s == nil || s.ocrService == nil {
		return ocr.Result{}, errors.New("共享 OCR 服务不可用")
	}
	return s.ocrService.Recognize(ctx, imagePath)
}


func (s *TFTService) GetHistorySnapshot(mode string) (TFTHistorySnapshot, error) {
	if s == nil || s.historyService == nil || s.lcuService == nil { return TFTHistorySnapshot{}, errors.New("TFT 历史服务不可用") }
	if !s.lcuService.Snapshot().Available { return TFTHistorySnapshot{Mode:mode,RankStatus:TFTRankStatusClientUnavailable,Matches:[]TFTMatchRecord{},Warning:"尚未连接游戏客户端"}, nil }
	puuid, err := s.currentPUUID()
	if err != nil { return TFTHistorySnapshot{Mode:mode,RankStatus:TFTRankStatusClientUnavailable,Matches:[]TFTMatchRecord{},Warning:"尚未连接或登录游戏客户端"}, nil }
	snapshot, err := s.historyService.Snapshot(puuid, mode)
	if err != nil { return TFTHistorySnapshot{}, err }
	return s.decorateHistorySnapshot(puuid, snapshot), nil
}

// GetAccountIdentity returns the current Riot ID for the browser overlay.
func (s *TFTService) GetAccountIdentity() (string, error) {
	if s == nil || s.lcuService == nil || !s.lcuService.Snapshot().Available {
		return "", errors.New("游戏客户端不可用")
	}
	result, err := s.lcuService.Get(context.Background(), "/lol-summoner/v1/current-summoner")
	if err != nil { return "", err }
	value, err := decodeTFTJSON(result.Body)
	if err != nil { return "", err }
	gameName := strings.TrimSpace(tftString(value, "gameName"))
	if gameName == "" { gameName = strings.TrimSpace(tftString(value, "game_name")) }
	tagLine := strings.TrimSpace(tftString(value, "tagLine"))
	if tagLine == "" { tagLine = strings.TrimSpace(tftString(value, "tag_line")) }
	if gameName != "" && tagLine != "" { return gameName + "#" + tagLine, nil }
	if gameName != "" { return gameName, nil }
	displayName := strings.TrimSpace(tftString(value, "displayName"))
	if displayName == "" { displayName = strings.TrimSpace(tftString(value, "summonerName")) }
	if displayName == "" { displayName = strings.TrimSpace(tftString(value, "name")) }
	return displayName, nil
}

func (s *TFTService) currentPUUID() (string, error) {
	result, err := s.lcuService.Get(context.Background(), "/lol-summoner/v1/current-summoner")
	if err != nil { return "", err }
	value, err := decodeTFTJSON(result.Body)
	if err != nil { return "", err }
	puuid := tftString(value, "puuid")
	if puuid == "" { return "", errors.New("当前账号缺少 PUUID") }
	return puuid, nil
}

func (s *TFTService) decorateHistorySnapshot(puuid string, snapshot TFTHistorySnapshot) TFTHistorySnapshot {
	s.mu.RLock()
	maxGames, batchGap := s.config.MaxGames, s.config.BatchGapMin
	s.mu.RUnlock()
	boundary, err := s.historyService.ManualBoundary(puuid, snapshot.Mode)
	if err != nil { snapshot.Warning = "读取手动批次边界失败：" + err.Error(); return snapshot }
	snapshot.Batch = BuildTFTBatchSummary(snapshot.Matches, boundary, maxGames, batchGap)
	return snapshot
}

func (s *TFTService) StartNewBatch(mode string) (int64, error) {
	s.logf("[TFT] 用户操作：开始新对局批次，mode=%s", mode)
	if s == nil || s.historyService == nil || s.lcuService == nil { return 0, errors.New("TFT 批次服务不可用") }
	if _, running := s.runtimeContext(); !running { return 0, errors.New("请先启动 TFT 模块") }
	puuid, err := s.currentPUUID()
	if err != nil { return 0, err }
	return s.historyService.StartNewBatch(puuid, mode, time.Now())
}

func (s *TFTService) UpdateSettings(mode string, maxGames, batchGapMin int) (config.TFTConfig, error) {
	s.logf("[TFT] 用户操作：更新设置，mode=%s max_games=%d batch_gap_min=%d", mode, maxGames, batchGapMin)
	if s == nil { return config.TFTConfig{}, errors.New("TFT 服务不可用") }
	s.mu.RLock()
	next := s.config
	s.mu.RUnlock()
	next.RankedMode, next.MaxGames, next.BatchGapMin = mode, maxGames, batchGapMin
	if err := next.Validate(); err != nil { return config.TFTConfig{}, err }
	if s.configManager != nil {
		if err := s.configManager.Save("tft.json", map[string]any{"ranked_mode":next.RankedMode,"max_games":next.MaxGames,"batch_gap_min":next.BatchGapMin}); err != nil {
			return config.TFTConfig{}, err
		}
	}
	s.mu.Lock()
	s.config = next
	s.health.RankedMode = next.RankedMode
	s.mu.Unlock()
	return next, nil
}

func (s *TFTService) RefreshHistory(mode string) (TFTHistorySnapshot, error) {
	s.logf("[TFT] 用户操作：刷新战绩，mode=%s", mode)
	if s == nil || s.historyService == nil || s.lcuService == nil { return TFTHistorySnapshot{}, errors.New("TFT 历史服务不可用") }
	if !s.lcuService.Snapshot().Available { return TFTHistorySnapshot{Mode:mode,RankStatus:TFTRankStatusClientUnavailable,Matches:[]TFTMatchRecord{},Warning:"尚未连接游戏客户端"}, nil }
	ctx, running := s.runtimeContext()
	if !running { return TFTHistorySnapshot{}, errors.New("请先启动 TFT 模块") }
	requestCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	snapshot, err := s.historyService.Refresh(requestCtx, mode)
	if err != nil { return snapshot, err }
	puuid, err := s.currentPUUID()
	if err != nil { return snapshot, err }
	return s.decorateHistorySnapshot(puuid, snapshot), nil
}

func (s *TFTService) Config() config.TFTConfig {
	if s == nil { return config.TFTConfig{} }
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

func (s *TFTService) GetHealth() TFTHealthSnapshot {
	if s == nil {
		return TFTHealthSnapshot{Status: "unavailable"}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.health
}

func (s *TFTService) runtimeContext() (context.Context, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtimeCtx, s.runtimeCtx != nil && s.runtimeCtx.Err() == nil
}

func (s *TFTService) Start(ctx context.Context) error {
	if s == nil {
		return errors.New("TFT 内置服务不可用")
	}
	if ctx == nil {
		return errors.New("TFT 启动上下文不可用")
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	alreadyRunning := s.health.Status == "ready" && s.runtimeCtx != nil && s.runtimeCtx.Err() == nil
	s.mu.RUnlock()
	if alreadyRunning {
		return nil
	}
	s.logf("[TFT] 模块启动开始：cache_root=%s", s.cacheDir)
	if err := ctx.Err(); err != nil {
		s.setStartFailure(err)
		return err
	}
	if s.cacheDir == "" {
		err := errors.New("TFT 缓存目录未配置")
		s.setStartFailure(err)
		return err
	}

	s.mu.Lock()
	s.health = TFTHealthSnapshot{Status: "starting", RankedMode: s.config.RankedMode, LogDirectoryReady: true}
	s.mu.Unlock()
	s.emitEvent("tft:health", s.GetHealth())

	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		wrapped := fmt.Errorf("初始化 TFT 专属缓存目录 %q: %w", s.cacheDir, err)
		s.setStartFailure(wrapped)
		return wrapped
	}
	s.mu.Lock()
	s.health.DataDirectoryReady = true
	s.health.CacheDirectoryReady = true
	s.mu.Unlock()
	s.logf("[TFT] 模块缓存目录已就绪：%s", s.cacheDir)
	if err := ctx.Err(); err != nil {
		s.setStartFailure(err)
		return err
	}

	runtimeCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	s.runtimeCtx = runtimeCtx
	s.cancel = cancel
	monitorDone := make(chan struct{})
	s.monitorDone = monitorDone
	s.health.Status = "ready"
	s.health.Error = ""
	s.mu.Unlock()
	s.emitEvent("tft:health", s.GetHealth())
	go func() {
		defer close(monitorDone)
		s.watchTFTStats(runtimeCtx)
	}()
	s.logf("[TFT] 模块启动完成；共享 LCU/OCR 服务由 Shared Manager 管理")
	screenshotDone := make(chan struct{})
	s.mu.Lock()
	s.screenshotDone = screenshotDone
	s.mu.Unlock()
	go func() {
		defer close(screenshotDone)
		s.watchSharedScreenshots(runtimeCtx)
	}()
	augmentVersionDone := make(chan struct{})
	s.mu.Lock()
	s.augmentVersionDone = augmentVersionDone
	s.mu.Unlock()
	go func() {
		defer close(augmentVersionDone)
		s.watchTFTAugmentVersion(runtimeCtx)
	}()

	return nil
}

func (s *TFTService) setStartFailure(err error) {
	s.mu.Lock()
	s.runtimeCtx = nil
	s.cancel = nil
	s.health.Status = "failed"
	s.health.Error = err.Error()
	s.mu.Unlock()
	s.emitEvent("tft:health", s.GetHealth())
}

func (s *TFTService) Stop(context.Context) error {
	if s == nil {
		return nil
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.Lock()
	cancel := s.cancel
	monitorDone := s.monitorDone
	screenshotDone := s.screenshotDone
	augmentVersionDone := s.augmentVersionDone
	s.health.Status = "stopping"
	s.mu.Unlock()
	s.emitEvent("tft:health", s.GetHealth())
	if cancel != nil {
		cancel()
	}
	if monitorDone != nil {
		<-monitorDone
	}
	if screenshotDone != nil { <-screenshotDone }
	if augmentVersionDone != nil { <-augmentVersionDone }
	s.mu.Lock()
	s.runtimeCtx = nil
	s.cancel = nil
	s.monitorDone = nil
	s.screenshotDone = nil
	s.augmentVersionDone = nil
	s.health.Status = "stopped"
	s.health.Error = ""
	s.logf("[TFT] 模块已停止")
	s.mu.Unlock()
	s.emitEvent("tft:health", s.GetHealth())
	return nil
}

type TFTModule struct {
	service *TFTService
	shared  *shared.Manager
}

func NewTFTModule(service *TFTService, managers ...*shared.Manager) *TFTModule {
	module := &TFTModule{service: service}
	if len(managers) > 0 {
		module.shared = managers[0]
	}
	return module
}

func (m *TFTModule) StartOnApplicationLaunch() bool { return false }

func (m *TFTModule) Start(ctx context.Context) error {
	if m == nil || m.service == nil {
		return errors.New("TFT 内置服务不可用")
	}
	if m.shared != nil {
		if err := m.shared.Acquire(ctx, "tft"); err != nil {
			return err
		}
	}
	if err := m.service.Start(ctx); err != nil {
		if m.shared != nil {
			return errors.Join(err, m.shared.Release(context.WithoutCancel(ctx), "tft"))
		}
		return err
	}
	return nil
}

func (m *TFTModule) Stop(ctx context.Context) error {
	if m == nil || m.service == nil {
		return nil
	}
	if err := m.service.Stop(ctx); err != nil {
		return err
	}
	if m.shared != nil {
		return m.shared.Release(ctx, "tft")
	}
	return nil
}