package desktop

import (
	"errors"
	"fmt"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou"
)

type KuaishouSettingsService struct {
	manager *config.Manager
	current config.KuaishouConfig
	adapter *kuaishou.Adapter
}

func NewKuaishouSettingsService(manager *config.Manager,current config.KuaishouConfig,adapter *kuaishou.Adapter)*KuaishouSettingsService{
	return &KuaishouSettingsService{manager:manager,current:current,adapter:adapter}
}

func(s *KuaishouSettingsService)GetSettings()config.KuaishouConfig{
	if s==nil{return config.DefaultKuaishouConfig()}
	if s.manager!=nil{
		if latest,err:=config.LoadTyped[config.KuaishouConfig](s.manager,"kuaishou.json",func(v config.KuaishouConfig)error{return v.Validate()});err==nil{s.current=latest}
	}
	return s.current
}

func(s *KuaishouSettingsService)UpdateRoomID(roomID string)(config.KuaishouConfig,error){
	if s==nil||s.manager==nil||s.adapter==nil{return config.KuaishouConfig{},errors.New("快手设置服务不可用")}
	latest,err:=config.LoadTyped[config.KuaishouConfig](s.manager,"kuaishou.json",func(v config.KuaishouConfig)error{return v.Validate()})
	if err!=nil{return config.KuaishouConfig{},err}
	next:=latest
	next.RoomID,err=config.NormalizeKuaishouRoomID(roomID)
	if err!=nil{return config.KuaishouConfig{},err}
	if err:=next.Validate();err!=nil{return config.KuaishouConfig{},err}
	if err:=s.adapter.SetRoomID(next.RoomID);err!=nil{return config.KuaishouConfig{},err}
	if err:=config.SaveTyped(s.manager,"kuaishou.json",next,func(v config.KuaishouConfig)error{return v.Validate()});err!=nil{
		_ = s.adapter.SetRoomID(latest.RoomID)
		return config.KuaishouConfig{},fmt.Errorf("保存快手设置失败：%w",err)
	}
	s.current=next
	return next,nil
}
