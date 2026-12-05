package desktop

import (
	"context"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/core"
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
}

func NewCoreService(app *core.App) *CoreService {
	return &CoreService{app: app}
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
	// LOL Hex may need up to 35 seconds to spawn and verify its local service.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return s.app.Modules().StartModule(ctx, name)
}

func (s *CoreService) StopModule(name string) error {
	defer s.publishSnapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return s.app.Modules().StopModule(ctx, name)
}

func (s *CoreService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	err := s.app.Start(ctx)
	s.publishSnapshot()
	return err
}

func (s *CoreService) ServiceShutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	err := s.app.Shutdown(ctx)
	s.publishSnapshot()
	return err
}
