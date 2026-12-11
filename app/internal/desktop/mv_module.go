package desktop

import (
	"context"
	"errors"
)

// MVModule is independently controlled from the music and Bilibili modules.
// It remains stopped on application launch until the user explicitly starts it.
type MVModule struct {
	service *MVService
}

func NewMVModule(service *MVService) *MVModule {
	return &MVModule{service: service}
}

func (m *MVModule) StartOnApplicationLaunch() bool { return false }

func (m *MVModule) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if m == nil || m.service == nil {
		return errors.New("MV service is unavailable")
	}
	m.service.setRunning(true)
	return nil
}

func (m *MVModule) Stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if m == nil || m.service == nil {
		return nil
	}
	m.service.setRunning(false)
	return nil
}
