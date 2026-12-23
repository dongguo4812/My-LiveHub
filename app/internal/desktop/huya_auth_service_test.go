package desktop

import (
	"context"
	"encoding/json"
	"testing"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/huya"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type huyaAuthServiceCredentialStore struct { data []byte }
func (s *huyaAuthServiceCredentialStore) Save(data []byte) error { s.data = append([]byte(nil), data...); return nil }
func (s *huyaAuthServiceCredentialStore) Load() ([]byte, error) {
	if len(s.data) == 0 { return nil, huya.ErrCredentialNotFound }
	return append([]byte(nil), s.data...), nil
}
func (s *huyaAuthServiceCredentialStore) Delete() error { s.data = nil; return nil }

type huyaStartupTestAdapter struct { connects int }
func (a *huyaStartupTestAdapter) ID() string { return "huya" }
func (a *huyaStartupTestAdapter) Connect(context.Context) error { a.connects++; return nil }
func (a *huyaStartupTestAdapter) Disconnect(context.Context) error { return nil }

func newHuyaStartupService(t *testing.T, withCredentials bool, roomID string) (*HuyaAuthService, *huyaStartupTestAdapter) {
	t.Helper()
	store := &huyaAuthServiceCredentialStore{}
	if withCredentials {
		data, err := json.Marshal(huya.Credentials{Cookie: "yyuid=123; udb_uid=123", UID: "123", Name: "测试账号", Avatar: "https://img.huya.com/avatar.png"})
		if err != nil { t.Fatal(err) }
		if err := store.Save(data); err != nil { t.Fatal(err) }
	}
	auth, err := huya.NewAuthManager(store, nil)
	if err != nil { t.Fatal(err) }
	adapter, err := huya.NewAdapter(auth, roomID, eventstream.NewBuffer(eventstream.NewBus()))
	if err != nil { t.Fatal(err) }
	manager := platform.NewManager()
	managerAdapter := &huyaStartupTestAdapter{}
	if err := manager.Register(managerAdapter); err != nil { t.Fatal(err) }
	if err := manager.Start(context.Background()); err != nil { t.Fatal(err) }
	service := NewHuyaAuthService(auth, manager)
	service.SetAdapter(adapter)
	return service, managerAdapter
}

func TestHuyaAuthServiceStartupRestoresSavedRoomConnection(t *testing.T) {
	service, adapter := newHuyaStartupService(t, true, "123456")
	if err := service.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil { t.Fatal(err) }
	if adapter.connects != 1 { t.Fatalf("connect attempts = %d, want 1", adapter.connects) }
}

func TestHuyaAuthServiceStartupSkipsWithoutSavedCredentials(t *testing.T) {
	service, adapter := newHuyaStartupService(t, false, "123456")
	if err := service.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil { t.Fatal(err) }
	if adapter.connects != 0 { t.Fatalf("connect attempts = %d, want 0", adapter.connects) }
}

func TestHuyaAuthServiceStartupSkipsWithoutRoomID(t *testing.T) {
	service, adapter := newHuyaStartupService(t, true, "")
	if err := service.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil { t.Fatal(err) }
	if adapter.connects != 0 { t.Fatalf("connect attempts = %d, want 0", adapter.connects) }
}
