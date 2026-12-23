package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/huya"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type HuyaAuthService struct {
	auth *huya.AuthManager
	platforms *platform.Manager
	adapter *huya.Adapter
}

func NewHuyaAuthService(auth *huya.AuthManager, managers ...*platform.Manager) *HuyaAuthService {
	service := &HuyaAuthService{auth: auth}
	if len(managers) > 0 {
		service.platforms = managers[0]
	}
	return service
}

func (s *HuyaAuthService) SetAdapter(adapter *huya.Adapter) {
	if s != nil {
		s.adapter = adapter
	}
}

// ServiceStartup restores Huya's saved room connection using the same lifecycle
// as Bilibili and Kuaishou. Missing or invalid local credentials never block UI startup.
func (s *HuyaAuthService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if s == nil || s.auth == nil || s.platforms == nil || s.adapter == nil || s.adapter.RoomID() == "" {
		return nil
	}
	account, err := s.auth.CurrentAccount(ctx)
	if err != nil || account == nil || !account.IsLogin {
		return nil
	}
	// The platform manager records connection failures in its snapshot. A
	// transient network or expired-cookie error must not prevent the UI opening.
	_ = s.platforms.Connect(ctx, "huya")
	return nil
}

func (s *HuyaAuthService) StartLogin() (huya.LoginSession, error) {
	if s == nil || s.auth == nil {
		return huya.LoginSession{}, errors.New("虎牙登录服务不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.auth.BeginLogin(ctx)
}

func (s *HuyaAuthService) PollLogin(sessionID string) (huya.LoginStatus, error) {
	if s == nil || s.auth == nil {
		return huya.LoginStatus{}, errors.New("虎牙登录服务不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return s.auth.PollLogin(ctx, sessionID)
}

func (s *HuyaAuthService) GetAccount() (*huya.Account, error) {
	if s == nil || s.auth == nil {
		return nil, errors.New("虎牙登录服务不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.auth.CurrentAccount(ctx)
}

func (s *HuyaAuthService) Logout() error {
	if s == nil || s.auth == nil {
		return errors.New("虎牙登录服务不可用")
	}
	if s.platforms != nil {
		for _, snapshot := range s.platforms.Snapshot() {
			if snapshot.PlatformID == "huya" && (snapshot.Status == platform.StatusConnected || snapshot.Status == platform.StatusFailed) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := s.platforms.Disconnect(ctx, "huya")
				cancel()
				if err != nil {
					return err
				}
				break
			}
		}
	}
	return s.auth.Logout()
}
