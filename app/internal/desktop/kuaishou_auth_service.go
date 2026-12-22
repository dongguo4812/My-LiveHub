package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou/streamcapture"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type KuaishouAuthService struct {
	auth *kuaishou.AuthManager
	platforms *platform.Manager
	adapter *kuaishou.Adapter
}

func NewKuaishouAuthService(auth *kuaishou.AuthManager, managers ...*platform.Manager) *KuaishouAuthService {
	service:=&KuaishouAuthService{auth:auth}
	if len(managers)>0{service.platforms=managers[0]}
	return service
}

func(s *KuaishouAuthService)SetAdapter(adapter *kuaishou.Adapter){if s!=nil{s.adapter=adapter}}

// ServiceStartup restores the saved Kuaishou room connection when both account
// credentials and a room ID are present. Failures are retained by the manager
// and never prevent the desktop UI from starting.
func(s *KuaishouAuthService)ServiceStartup(ctx context.Context,_ application.ServiceOptions)error{
	if s==nil||s.auth==nil||s.platforms==nil||s.adapter==nil||s.adapter.RoomID()==""{return nil}
	account,err:=s.auth.CurrentAccount(ctx)
	if err!=nil||account==nil||!account.IsLogin{return nil}
	_ = s.platforms.Connect(ctx,"kuaishou")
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

// CaptureStreamInfo listens for up to 90 seconds while Kuaishou Live Companion
// is starting a broadcast, then returns the extracted RTMP server and key.
func (s *KuaishouAuthService) CaptureStreamInfo() (KuaishouStreamInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	info, err := streamcapture.Capture(ctx)
	if err != nil {
		return KuaishouStreamInfo{}, err
	}
	return KuaishouStreamInfo{
		Server: info.Server,
		Key: info.Key,
		Process: info.Process,
	}, nil
}
