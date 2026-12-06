package desktop

import (
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func TestDebugLoggingPreferencePersistsAndChangesSharedLevel(t *testing.T) {
	manager, err := config.NewManager(fstest.MapFS{
		"app.json": {Data: []byte(`{"config_version":1,"appearance":{"theme":"dark","accent_color":"indigo"},"logging":{"retention_days":14,"show_debug":false},"window":{"close_behavior":"minimize_to_tray"}}`)},
	}, t.TempDir())
	if err != nil { t.Fatal(err) }
	current, err := config.LoadTyped[config.AppConfig](manager, "app.json", func(value config.AppConfig) error { return value.Validate() })
	if err != nil { t.Fatal(err) }

	level := &slog.LevelVar{}
	level.Set(slog.LevelInfo)
	service := NewAppearanceService(manager, current)
	ConfigureAppearanceServiceDebugLevel(service, level)

	if service.GetDebugLoggingEnabled() { t.Fatal("DEBUG logging must be disabled by default") }
	enabled, err := service.UpdateDebugLoggingEnabled(true)
	if err != nil { t.Fatal(err) }
	if !enabled || level.Level() != slog.LevelDebug { t.Fatalf("enabling DEBUG did not update shared level: enabled=%t level=%s", enabled, level.Level()) }

	reloaded, err := config.LoadTyped[config.AppConfig](manager, "app.json", func(value config.AppConfig) error { return value.Validate() })
	if err != nil { t.Fatal(err) }
	if !reloaded.Logging.ShowDebug { t.Fatal("DEBUG preference was not persisted") }

	enabled, err = service.UpdateDebugLoggingEnabled(false)
	if err != nil { t.Fatal(err) }
	if enabled || level.Level() != slog.LevelInfo { t.Fatalf("disabling DEBUG did not restore INFO level: enabled=%t level=%s", enabled, level.Level()) }
}
