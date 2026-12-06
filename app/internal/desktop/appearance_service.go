package desktop

import (
	"errors"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	applogging "github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

type AppearanceService struct {
	manager *config.Manager
	current config.AppConfig
	fileLogger *applogging.FileLogger
	eventLogger applogging.Logger
}

func NewAppearanceService(manager *config.Manager, current config.AppConfig, logger ...*applogging.FileLogger) *AppearanceService {
	service := &AppearanceService{manager: manager, current: current}
	if len(logger) > 0 {
		service.fileLogger = logger[0]
	}
	return service
}

func (s *AppearanceService) setLogger(logger applogging.Logger) {
	if s == nil || logger == nil { return }
	s.eventLogger = applogging.WithModule(logger, "appearance")
}

func ConfigureAppearanceServiceLogger(s *AppearanceService, logger applogging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *AppearanceService) log() applogging.Logger {
	if s == nil { return applogging.NewModuleLogger(nil, "appearance") }
	if s.eventLogger != nil { return s.eventLogger }
	return applogging.NewModuleLogger(nil, "appearance")
}

func (s *AppearanceService) GetAppearance() config.AppearanceConfig {
	if s == nil {
		return config.DefaultAppearanceConfig()
	}
	return s.current.Appearance
}

func (s *AppearanceService) UpdateAppearance(theme, accentColor string) (config.AppearanceConfig, error) {
	s.log().Info("用户操作：更新外观", "theme", theme, "accent", accentColor)
	if s == nil || s.manager == nil {
		return config.AppearanceConfig{}, errors.New("appearance configuration service is unavailable")
	}
	next := config.AppearanceConfig{Theme: theme, AccentColor: accentColor}
	if err := next.Validate(); err != nil {
		return config.AppearanceConfig{}, err
	}
	updated := s.current
	updated.Appearance = next
	if err := config.SaveTyped(s.manager, "app.json", updated, func(value config.AppConfig) error { return value.Validate() }); err != nil {
		return config.AppearanceConfig{}, err
	}
	s.current = updated
	return next, nil
}

func (s *AppearanceService) GetLogRetentionDays() int {
	if s == nil || s.current.Logging.RetentionDays == 0 {
		return config.DefaultLogRetentionDays
	}
	return s.current.Logging.RetentionDays
}

func (s *AppearanceService) UpdateLogRetentionDays(days int) (int, error) {
	s.log().Info("用户操作：修改日志保留天数", "days", days)
	if s == nil || s.manager == nil {
		return 0, errors.New("logging configuration service is unavailable")
	}
	if days < 1 || days > 365 {
		return 0, errors.New("log retention days must be between 1 and 365")
	}
	previousDays := s.GetLogRetentionDays()
	if s.fileLogger != nil {
		if err := s.fileLogger.SetRetentionDays(days); err != nil {
			return 0, err
		}
	}
	updated := s.current
	updated.Logging.RetentionDays = days
	if err := config.SaveTyped(s.manager, "app.json", updated, func(value config.AppConfig) error { return value.Validate() }); err != nil {
		if s.fileLogger != nil {
			_ = s.fileLogger.SetRetentionDays(previousDays)
		}
		return 0, err
	}
	s.current = updated
	return days, nil
}

func (s *AppearanceService) GetWindowCloseBehavior() string {
	if s == nil || s.current.Window.CloseBehavior == "" {
		return config.WindowCloseMinimizeToTray
	}
	return s.current.Window.CloseBehavior
}

func (s *AppearanceService) UpdateWindowCloseBehavior(behavior string) (string, error) {
	s.log().Info("用户操作：修改关闭行为", "behavior", behavior)
	if s == nil || s.manager == nil {
		return "", errors.New("window configuration service is unavailable")
	}
	if behavior != config.WindowCloseMinimizeToTray && behavior != config.WindowCloseExit {
		return "", errors.New("unsupported window close behavior")
	}
	updated := s.current
	updated.Window.CloseBehavior = behavior
	if err := config.SaveTyped(s.manager, "app.json", updated, func(value config.AppConfig) error { return value.Validate() }); err != nil {
		return "", err
	}
	s.current = updated
	return behavior, nil
}
