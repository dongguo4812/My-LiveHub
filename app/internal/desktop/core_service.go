package desktop

import (
	"context"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/core"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// CoreService exposes core state and independent module lifecycle controls to the
// frontend, and connects the core lifecycle to Wails' service lifecycle.
type CoreStatusSnapshot struct {
	Status  core.AppSnapshot       `json:"status"`
	Modules []core.ModuleSnapshot `json:"modules"`
}

type CoreService struct {
	app *core.App
	mu sync.RWMutex
	snapshotEmitter func(CoreStatusSnapshot)
	logger logging.Logger
}

func NewCoreService(app *core.App) *CoreService {
	return &CoreService{app: app, logger: logging.NewModuleLogger(nil, "core")}
}

func (s *CoreService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "core")
}

func ConfigureCoreServiceLogger(s *CoreService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func AttachCoreStatusSnapshotEmitter(s *CoreService, emit func(CoreStatusSnapshot)) {
	if s == nil { return }
	s.mu.Lock()
	s.snapshotEmitter = emit
	s.mu.Unlock()
	s.publishSnapshot()
}

func (s *CoreService) publishSnapshot() {
	if s == nil || s.app == nil { return }
	s.mu.RLock()
	emit := s.snapshotEmitter
	s.mu.RUnlock()
	if emit == nil { return }
	emit(CoreStatusSnapshot{Status: s.app.Snapshot(), Modules: s.app.Modules().Snapshot()})
}

func (s *CoreService) GetStatus() core.AppSnapshot {
	return s.app.Snapshot()
}

func (s *CoreService) GetModules() []core.ModuleSnapshot {
	return s.app.Modules().Snapshot()
}

func (s *CoreService) StartModule(name string) error {
	defer s.publishSnapshot()
	if s.logger != nil { s.logger.Info("module start requested", "module_name", name) }
	// LOL Hex may need up to 35 seconds to spawn and verify its local service.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := s.app.Modules().StartModule(ctx, name)
	if s.logger != nil {
		if err != nil { s.logger.Error("module start failed", "module_name", name, "error", err) } else { s.logger.Info("module started", "module_name", name) }
	}
	return err
}

func (s *CoreService) StopModule(name string) error {
	defer s.publishSnapshot()
	if s.logger != nil { s.logger.Info("module stop requested", "module_name", name) }
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	err := s.app.Modules().StopModule(ctx, name)
	if s.logger != nil {
		if err != nil { s.logger.Error("module stop failed", "module_name", name, "error", err) } else { s.logger.Info("module stopped", "module_name", name) }
	}
	return err
}

func (s *CoreService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	err := s.app.Start(ctx)
	if s.logger != nil { if err != nil { s.logger.Error("application service startup failed", "error", err) } else { s.logger.Info("application service started") } }
	s.publishSnapshot()
	return err
}

func (s *CoreService) ServiceShutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	err := s.app.Shutdown(ctx)
	if s.logger != nil { if err != nil { s.logger.Error("application shutdown failed", "error", err) } else { s.logger.Info("application shutdown completed") } }
	s.publishSnapshot()
	return err
}
