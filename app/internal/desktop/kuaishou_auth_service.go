package desktop

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou/streamcapture"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type KuaishouAuthService struct {
	auth *kuaishou.AuthManager
	platforms *platform.Manager
	configManager *config.Manager
	adapter *kuaishou.Adapter
	autoMu sync.RWMutex
	autoCancel context.CancelFunc
	autoStreamInfo *KuaishouStreamInfo
}

func NewKuaishouAuthService(auth *kuaishou.AuthManager, manager *platform.Manager, configManager *config.Manager) *KuaishouAuthService {
	return &KuaishouAuthService{auth: auth, platforms: manager, configManager: configManager}
}

func(s *KuaishouAuthService)SetAdapter(adapter *kuaishou.Adapter){if s!=nil{s.adapter=adapter}}

// ServiceStartup restores the saved Kuaishou room connection when both account
// credentials and a room ID are present. Failures are retained by the manager
// and never prevent the desktop UI from starting.
func (s *KuaishouAuthService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if s == nil { return nil }
	// Restore the persisted preference independently from login/room setup.
	// The monitor remains idle until the Kuaishou adapter is connected.
	if s.configManager != nil {
		saved, err := config.LoadTyped[config.KuaishouConfig](s.configManager, "kuaishou.json", func(v config.KuaishouConfig) error { return v.Validate() })
		if err != nil { return err }
		if saved.AutoCaptureEnabled { s.setAutoCaptureRuntimeEnabled(true) }
	}
	if s.auth == nil || s.platforms == nil || s.adapter == nil || s.adapter.RoomID() == "" { return nil }
	account, err := s.auth.CurrentAccount(ctx)
	if err != nil || account == nil || !account.IsLogin { return nil }
	_ = s.platforms.Connect(ctx, "kuaishou")
	return nil
}

func(s *KuaishouAuthService)connectAfterLogin(){
	if s==nil||s.platforms==nil||s.adapter==nil||s.adapter.RoomID()==""{return}
	ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second);defer cancel()
	_ = s.platforms.Connect(ctx,"kuaishou")
}

func(s *KuaishouAuthService)StartLogin()(kuaishou.LoginSession,error){
	if s==nil||s.auth==nil{return kuaishou.LoginSession{},errors.New("快手登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
	return s.auth.BeginLogin(ctx)
}

func(s *KuaishouAuthService)PollLogin(sessionID string)(kuaishou.LoginStatus,error){
	if s==nil||s.auth==nil{return kuaishou.LoginStatus{},errors.New("快手登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),80*time.Second);defer cancel()
	status,err:=s.auth.PollLogin(ctx,sessionID)
	if err==nil&&status.Status=="success"{s.connectAfterLogin()}
	return status,err
}

func(s *KuaishouAuthService)GetAccount()(*kuaishou.Account,error){
	if s==nil||s.auth==nil{return nil,errors.New("快手登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
	return s.auth.CurrentAccount(ctx)
}

func(s *KuaishouAuthService)Logout()error{
	if s==nil||s.auth==nil{return errors.New("快手登录服务不可用")}
	if s.platforms!=nil{
		for _,snapshot:=range s.platforms.Snapshot(){
			if snapshot.PlatformID=="kuaishou"&&(snapshot.Status==platform.StatusConnected||snapshot.Status==platform.StatusFailed){
				ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
				err:=s.platforms.Disconnect(ctx,"kuaishou");cancel()
				if err!=nil{return err}
				break
			}
		}
	}
	return s.auth.Logout()
}


// KuaishouStreamInfo contains the RTMP server and stream key extracted from
// the local Kuaishou Live Companion process.
type KuaishouStreamInfo struct {
	Server  string `json:"server"`
	Key     string `json:"key"`
	Process string `json:"process"`
}

// CaptureStreamInfo scans Kuaishou Live Companion for at most ten seconds.
func (s *KuaishouAuthService) CaptureStreamInfo() (KuaishouStreamInfo, error) {
	// The elevated helper scans for ten seconds; allow additional time for the UAC consent interaction.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := streamcapture.CaptureElevated(ctx)
	if err != nil { return KuaishouStreamInfo{}, err }
	result := KuaishouStreamInfo{Server: info.Server, Key: info.Key, Process: info.Process}
	s.storeStreamInfo(result)
	return result, nil
}

// SetAutoCaptureEnabled persists the preference before changing the runtime observer.
// The observer checks system live status only while the Kuaishou platform is connected.
func (s *KuaishouAuthService) SetAutoCaptureEnabled(enabled bool) error {
	if s == nil || s.configManager == nil { return errors.New("快手配置服务不可用") }
	saved, err := config.LoadTyped[config.KuaishouConfig](s.configManager, "kuaishou.json", func(v config.KuaishouConfig) error { return v.Validate() })
	if err != nil { return err }
	saved.AutoCaptureEnabled = enabled
	if err := config.SaveTyped(s.configManager, "kuaishou.json", saved, func(v config.KuaishouConfig) error { return v.Validate() }); err != nil {
		return errors.New("保存快手自动获取推流码设置失败：" + err.Error())
	}
	s.setAutoCaptureRuntimeEnabled(enabled)
	return nil
}

func (s *KuaishouAuthService) setAutoCaptureRuntimeEnabled(enabled bool) {
	if s == nil { return }
	s.autoMu.Lock()
	if enabled {
		if s.autoCancel != nil { s.autoMu.Unlock(); return }
		ctx, cancel := context.WithCancel(context.Background())
		s.autoCancel = cancel
		s.autoMu.Unlock()
		go s.runAutoCaptureMonitor(ctx)
		return
	}
	cancel := s.autoCancel
	s.autoCancel = nil
	s.autoMu.Unlock()
	if cancel != nil { cancel() }
}

// ServiceShutdown stops runtime work without changing the persisted user preference.
func (s *KuaishouAuthService) ServiceShutdown() error {
	s.setAutoCaptureRuntimeEnabled(false)
	return nil
}

// IsAutoCaptureEnabled reports whether the app-scoped automatic observer is running.
func (s *KuaishouAuthService) IsAutoCaptureEnabled() bool {
	if s == nil { return false }
	s.autoMu.RLock()
	defer s.autoMu.RUnlock()
	return s.autoCancel != nil
}

// GetAutoCaptureStreamInfo returns the latest shared manual/automatic result.
func (s *KuaishouAuthService) GetAutoCaptureStreamInfo() *KuaishouStreamInfo {
	if s == nil { return nil }
	s.autoMu.RLock()
	defer s.autoMu.RUnlock()
	if s.autoStreamInfo == nil { return nil }
	copy := *s.autoStreamInfo
	return &copy
}

func (s *KuaishouAuthService) storeStreamInfo(info KuaishouStreamInfo) {
	if s == nil { return }
	s.autoMu.Lock()
	copy := info
	s.autoStreamInfo = &copy
	s.autoMu.Unlock()
}

func (s *KuaishouAuthService) isConnectedAndLive() bool {
	if s == nil || s.platforms == nil { return false }
	for _, snapshot := range s.platforms.Snapshot() {
		if snapshot.PlatformID == "kuaishou" {
			return snapshot.Status == platform.StatusConnected && snapshot.LiveStatus == "live"
		}
	}
	return false
}

func (s *KuaishouAuthService) runAutoCaptureMonitor(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// Treat the first one-second sample as a possible live edge so enabling
	// auto capture while already live starts the memory watcher immediately.
	lastLive := false
	var watchCancel context.CancelFunc
	var watchDone chan struct{}
	stopWatch := func() {
		if watchCancel != nil { watchCancel(); watchCancel = nil }
		if watchDone != nil { <-watchDone; watchDone = nil }
	}
	defer stopWatch()
	for {
		select {
		case <-ctx.Done(): return
		case <-ticker.C:
			live := s.isConnectedAndLive()
			if live && !lastLive {
				watchCtx, cancel := context.WithCancel(ctx)
				watchCancel = cancel
				watchDone = make(chan struct{})
				go func(done chan struct{}) {
					defer close(done)
					_ = streamcapture.WatchElevated(watchCtx, func(info streamcapture.StreamInfo) {
						s.storeStreamInfo(KuaishouStreamInfo{Server: info.Server, Key: info.Key, Process: info.Process})
					})
				}(watchDone)
			} else if !live && lastLive {
				stopWatch()
			}
			lastLive = live
		}
	}
}
