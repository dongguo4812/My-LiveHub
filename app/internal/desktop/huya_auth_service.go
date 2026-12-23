package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform/huya"
)

type HuyaAuthService struct { auth *huya.AuthManager; platforms *platform.Manager }

func NewHuyaAuthService(auth *huya.AuthManager, managers ...*platform.Manager) *HuyaAuthService { s:=&HuyaAuthService{auth:auth};if len(managers)>0{s.platforms=managers[0]};return s }

func (s *HuyaAuthService) StartLogin() (huya.LoginSession,error) {
	if s==nil||s.auth==nil{return huya.LoginSession{},errors.New("虎牙登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
	return s.auth.BeginLogin(ctx)
}

func (s *HuyaAuthService) PollLogin(sessionID string) (huya.LoginStatus,error) {
	if s==nil||s.auth==nil{return huya.LoginStatus{},errors.New("虎牙登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
	return s.auth.PollLogin(ctx,sessionID)
}

func (s *HuyaAuthService) GetAccount() (*huya.Account,error) {
	if s==nil||s.auth==nil{return nil,errors.New("虎牙登录服务不可用")}
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
	return s.auth.CurrentAccount(ctx)
}

func (s *HuyaAuthService) Logout() error {
	if s==nil||s.auth==nil{return errors.New("虎牙登录服务不可用")}
	if s.platforms!=nil {
		for _,snapshot:=range s.platforms.Snapshot(){
			if snapshot.PlatformID=="huya"&&(snapshot.Status==platform.StatusConnected||snapshot.Status==platform.StatusFailed){
				ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
				err:=s.platforms.Disconnect(ctx,"huya");cancel();if err!=nil{return err};break
			}
		}
	}
	return s.auth.Logout()
}
