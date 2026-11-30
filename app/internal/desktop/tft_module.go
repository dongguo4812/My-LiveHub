package desktop

import (
	"context"
	"errors"
	"sync"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

// TFTService owns TFT-only configuration and runtime lifecycle state.
// Data access, history persistence, and overlay resources are added in later phases.
type TFTService struct {
	config config.TFTConfig

	mu      sync.RWMutex
	running bool
}

func NewTFTService(cfg config.TFTConfig) *TFTService {
	return &TFTService{config: cfg}
}

func (s *TFTService) Config() config.TFTConfig {
	if s == nil {
		return config.TFTConfig{}
	}
	return s.config
}

func (s *TFTService) IsRunning() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

type TFTModule struct {
	service *TFTService
}

func NewTFTModule(service *TFTService) *TFTModule {
	return &TFTModule{service: service}
}

// TFT remains explicitly controlled until its data/runtime implementation is ready.
func (m *TFTModule) StartOnApplicationLaunch() bool { return false }

func (m *TFTModule) Start(context.Context) error {
	if m == nil || m.service == nil {
		return errors.New("TFT 内置服务不可用")
	}
	m.service.mu.Lock()
	m.service.running = true
	m.service.mu.Unlock()
	return nil
}

func (m *TFTModule) Stop(context.Context) error {
	if m == nil || m.service == nil {
		return nil
	}
	m.service.mu.Lock()
	m.service.running = false
	m.service.mu.Unlock()
	return nil
}
