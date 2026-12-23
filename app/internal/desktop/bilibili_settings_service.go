package desktop

import (
	"fmt"
	"errors"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/bilibili"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

type BilibiliSettingsService struct {
	manager *config.Manager
	current config.BilibiliConfig
	adapter *bilibili.Adapter
	fanMedalRoomUpdater interface { SetRoomID(int) }
	logger logging.Logger
}

func (s *BilibiliSettingsService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "bilibili")
}

func ConfigureBilibiliSettingsServiceLogger(s *BilibiliSettingsService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *BilibiliSettingsService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "bilibili") }
	logger.Info(fmt.Sprintf(format, args...))
}

func NewBilibiliSettingsService(manager *config.Manager, current config.BilibiliConfig, adapter *bilibili.Adapter, roomUpdaters ...interface { SetRoomID(int) }) *BilibiliSettingsService {
	service := &BilibiliSettingsService{manager:manager, current:current, adapter:adapter}
	if len(roomUpdaters) > 0 { service.fanMedalRoomUpdater = roomUpdaters[0] }
	return service
}

func (s *BilibiliSettingsService) GetSettings() config.BilibiliConfig {
	if s == nil { return config.DefaultBilibiliConfig() }
	if s.manager != nil {
		if latest, err := config.LoadTyped[config.BilibiliConfig](s.manager, "bilibili.json", func(value config.BilibiliConfig) error { return value.Validate() }); err == nil {
			s.current = latest
		}
	}
	return s.current
}

func (s *BilibiliSettingsService) UpdateRoomID(roomID int) (config.BilibiliConfig, error) {
	s.logf("[Bilibili设置] 用户操作：修改直播间 room_id=%d", roomID)
	if s == nil || s.manager == nil || s.adapter == nil { return config.BilibiliConfig{}, errors.New("Bilibili settings service is unavailable") }
	latest, err := config.LoadTyped[config.BilibiliConfig](s.manager, "bilibili.json", func(value config.BilibiliConfig) error { return value.Validate() })
	if err != nil { return config.BilibiliConfig{}, err }
	next := latest
	next.RoomID = roomID
	if err := next.Validate(); err != nil { return config.BilibiliConfig{}, err }
	if err := s.adapter.SetRoomID(roomID); err != nil { return config.BilibiliConfig{}, err }
	if err := config.SaveTyped(s.manager, "bilibili.json", next, func(value config.BilibiliConfig) error { return value.Validate() }); err != nil {
		_ = s.adapter.SetRoomID(latest.RoomID)
		return config.BilibiliConfig{}, err
	}
	s.current = next
	if s.fanMedalRoomUpdater != nil { s.fanMedalRoomUpdater.SetRoomID(roomID) }
	return next, nil
}
