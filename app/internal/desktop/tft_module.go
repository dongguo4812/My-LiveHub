package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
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
}

// TFTService owns TFT-only configuration, storage namespaces, and runtime
// cancellation. It does not share LOL Hex files or process state.
type TFTService struct {
	config  config.TFTConfig
	rootDir string

	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	health      TFTHealthSnapshot
	runtimeCtx  context.Context
	cancel      context.CancelFunc
}

func NewTFTService(cfg config.TFTConfig, dataRoot string) *TFTService {
	return &TFTService{
		config:  cfg,
		rootDir: strings.TrimSpace(dataRoot),
		health: TFTHealthSnapshot{
			Status:     "stopped",
			RankedMode: cfg.RankedMode,
		},
	}
}

func (s *TFTService) Config() config.TFTConfig {
	if s == nil {
		return config.TFTConfig{}
	}
	return s.config
}

// GetHealth is exposed to the frontend for a TFT-specific readiness view.
func (s *TFTService) GetHealth() TFTHealthSnapshot {
	if s == nil {
		return TFTHealthSnapshot{Status: "unavailable"}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.health
}

// runtimeContext is reserved for later TFT workers. The context is detached
// from the short-lived RPC timeout and is cancelled only by module Stop.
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
	if err := ctx.Err(); err != nil {
		s.setStartFailure(err)
		return err
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	alreadyRunning := s.health.Status == "ready" && s.runtimeCtx != nil && s.runtimeCtx.Err() == nil
	s.mu.RUnlock()
	if alreadyRunning {
		return nil
	}
	if s.rootDir == "" {
		err := errors.New("TFT 数据目录未配置")
		s.setStartFailure(err)
		return err
	}

	s.mu.Lock()
	s.health = TFTHealthSnapshot{Status: "starting", RankedMode: s.config.RankedMode}
	s.mu.Unlock()

	directories := []struct {
		path string
		mark func(*TFTHealthSnapshot)
	}{
		{filepath.Join(s.rootDir, "data"), func(h *TFTHealthSnapshot) { h.DataDirectoryReady = true }},
		{filepath.Join(s.rootDir, "cache"), func(h *TFTHealthSnapshot) { h.CacheDirectoryReady = true }},
		{filepath.Join(s.rootDir, "logs"), func(h *TFTHealthSnapshot) { h.LogDirectoryReady = true }},
	}
	for _, directory := range directories {
		if err := os.MkdirAll(directory.path, 0o700); err != nil {
			wrapped := fmt.Errorf("初始化 TFT 专属目录 %q: %w", directory.path, err)
			s.setStartFailure(wrapped)
			return wrapped
		}
		s.mu.Lock()
		directory.mark(&s.health)
		s.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		s.setStartFailure(err)
		return err
	}

	// StartModule's RPC context is time-limited and cancelled when the call
	// returns. Detach that deadline so module-owned workers can live until Stop.
	runtimeCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	s.runtimeCtx = runtimeCtx
	s.cancel = cancel
	s.health.Status = "ready"
	s.health.Error = ""
	s.mu.Unlock()
	return nil
}

func (s *TFTService) setStartFailure(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runtimeCtx = nil
	s.cancel = nil
	s.health.Status = "failed"
	s.health.Error = err.Error()
}

func (s *TFTService) Stop(context.Context) error {
	if s == nil {
		return nil
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.Lock()
	cancel := s.cancel
	s.health.Status = "stopping"
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	s.mu.Lock()
	s.runtimeCtx = nil
	s.cancel = nil
	s.health.Status = "stopped"
	s.health.Error = ""
	s.mu.Unlock()
	return nil
}

type TFTModule struct {
	service *TFTService
}

func NewTFTModule(service *TFTService) *TFTModule {
	return &TFTModule{service: service}
}

// TFT remains explicitly controlled until the user starts it.
func (m *TFTModule) StartOnApplicationLaunch() bool { return false }

func (m *TFTModule) Start(ctx context.Context) error {
	if m == nil || m.service == nil {
		return errors.New("TFT 内置服务不可用")
	}
	return m.service.Start(ctx)
}

func (m *TFTModule) Stop(ctx context.Context) error {
	if m == nil || m.service == nil {
		return nil
	}
	return m.service.Stop(ctx)
}
