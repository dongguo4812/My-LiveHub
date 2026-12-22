package desktop

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func newKuaishouAuthServiceTestConfig(t *testing.T) *config.Manager {
	t.Helper()
	manager, err := config.NewManager(fstest.MapFS{
		"kuaishou.json": {Data: []byte(`{"room_id":"","auto_capture_enabled":false}`)},
	}, t.TempDir())
	if err != nil { t.Fatal(err) }
	return manager
}

func TestSetAutoCaptureEnabledPersistsPreference(t *testing.T) {
	manager := newKuaishouAuthServiceTestConfig(t)
	service := &KuaishouAuthService{configManager: manager}

	if err := service.SetAutoCaptureEnabled(true); err != nil { t.Fatal(err) }
	saved, err := config.LoadTyped[config.KuaishouConfig](manager, "kuaishou.json", func(v config.KuaishouConfig) error { return v.Validate() })
	if err != nil { t.Fatal(err) }
	if !saved.AutoCaptureEnabled { t.Fatal("enabled preference was not persisted") }
	if !service.IsAutoCaptureEnabled() { t.Fatal("runtime monitor was not enabled") }

	if err := service.SetAutoCaptureEnabled(false); err != nil { t.Fatal(err) }
	saved, err = config.LoadTyped[config.KuaishouConfig](manager, "kuaishou.json", func(v config.KuaishouConfig) error { return v.Validate() })
	if err != nil { t.Fatal(err) }
	if saved.AutoCaptureEnabled { t.Fatal("disabled preference was not persisted") }
	if service.IsAutoCaptureEnabled() { t.Fatal("runtime monitor was not disabled") }
}

func TestServiceStartupRestoresAutomaticCapturePreference(t *testing.T) {
	manager := newKuaishouAuthServiceTestConfig(t)
	if err := config.SaveTyped(manager, "kuaishou.json", config.KuaishouConfig{AutoCaptureEnabled: true}, func(v config.KuaishouConfig) error { return v.Validate() }); err != nil {
		t.Fatal(err)
	}
	service := &KuaishouAuthService{configManager: manager}
	if err := service.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil { t.Fatal(err) }
	if !service.IsAutoCaptureEnabled() { t.Fatal("startup did not restore enabled preference") }
	if err := service.ServiceShutdown(); err != nil { t.Fatal(err) }
	if service.IsAutoCaptureEnabled() { t.Fatal("shutdown did not stop runtime monitor") }
	saved, err := config.LoadTyped[config.KuaishouConfig](manager, "kuaishou.json", func(v config.KuaishouConfig) error { return v.Validate() })
	if err != nil { t.Fatal(err) }
	if !saved.AutoCaptureEnabled { t.Fatal("shutdown unexpectedly cleared the persisted preference") }
}
