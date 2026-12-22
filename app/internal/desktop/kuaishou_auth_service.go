package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou"
)

type KuaishouAuthService struct { auth *kuaishou.AuthManager }

func NewKuaishouAuthService(auth *kuaishou.AuthManager) *KuaishouAuthService {
	return &KuaishouAuthService{auth:auth}
}

func (s *KuaishouAuthService) StartLogin() (kuaishou.LoginSession,error) {
	if s==nil || s.auth==nil { return kuaishou.LoginSession{},errors.New("快手登录服务不可用") }
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second); defer cancel()
	return s.auth.BeginLogin(ctx)
}

func (s *KuaishouAuthService) PollLogin(sessionID string) (kuaishou.LoginStatus,error) {
	if s==nil || s.auth==nil { return kuaishou.LoginStatus{},errors.New("快手登录服务不可用") }
	ctx,cancel:=context.WithTimeout(context.Background(),80*time.Second); defer cancel()
	return s.auth.PollLogin(ctx,sessionID)
}

func (s *KuaishouAuthService) GetAccount() (*kuaishou.Account,error) {
	if s==nil || s.auth==nil { return nil,errors.New("快手登录服务不可用") }
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second); defer cancel()
	return s.auth.CurrentAccount(ctx)
}

func (s *KuaishouAuthService) Logout() error {
	if s==nil || s.auth==nil { return errors.New("快手登录服务不可用") }
	return s.auth.Logout()
}
