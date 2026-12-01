package lolhex

import (
	"context"
	"errors"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/shared"
)

type LOLHexModule struct {
	service *LOLHexService
	shared  *shared.Manager
}

func NewLOLHexModule(service *LOLHexService, managers ...*shared.Manager) *LOLHexModule {
	module := &LOLHexModule{service: service}
	if len(managers) > 0 {
		module.shared = managers[0]
	}
	return module
}

func (m *LOLHexModule) StartOnApplicationLaunch() bool { return false }

func (m *LOLHexModule) Start(ctx context.Context) error {
	if m == nil || m.service == nil {
		return errors.New("LOL Hex 内置服务不可用，请检查程序资源文件是否完整")
	}
	if status:=m.service.GetStatus();status.External {
		return errors.New("检测到旧的外部 LOL Hex 服务正在占用端口，请先关闭旧服务再启动 Go 模块")
	}
	if m.shared != nil {
		if err := m.shared.Acquire(ctx, "hex"); err != nil {
			return err
		}
	}
	releaseOnFailure := func(startErr error) error {
		if m.shared == nil {
			return startErr
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		return errors.Join(startErr, m.shared.Release(cleanupCtx, "hex"))
	}
	status, err := m.service.startWithContext(ctx)
	if err != nil {
		// Keep shared services leased while an owned Go runtime is still completing shutdown.
		if m.service.GetStatus().Owned {
			return err
		}
		return releaseOnFailure(err)
	}
	if status.External {
		return releaseOnFailure(errors.New("LOL Hex 当前由外部启动，My-LiveHub 不会接管该进程；请先关闭外部实例"))
	}
	return nil
}

func (m *LOLHexModule) Stop(ctx context.Context) error {
	if m == nil || m.service == nil {
		return nil
	}
	// Release the shared dependencies only after the Hex process has completed
	// its own shutdown. A failed Hex shutdown must retain its shared reference.
	if err := m.service.stopIfOwnedWithContext(ctx); err != nil {
		return err
	}
	if m.shared != nil {
		return m.shared.Release(ctx, "hex")
	}
	return nil
}
