package desktop

import (
	"errors"
	"fmt"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

type HuyaSettingsService struct { manager *config.Manager; current config.HuyaConfig }

func NewHuyaSettingsService(manager *config.Manager,current config.HuyaConfig)*HuyaSettingsService {
	return &HuyaSettingsService{manager:manager,current:current}
}

func (s *HuyaSettingsService) GetSettings() config.HuyaConfig {
	if s==nil{return config.DefaultHuyaConfig()}
	if s.manager!=nil {
		if latest,err:=config.LoadTyped[config.HuyaConfig](s.manager,"huya.json",func(v config.HuyaConfig)error{return v.Validate()});err==nil{s.current=latest}
	}
	return s.current
}

func (s *HuyaSettingsService) UpdateRoomID(roomID string)(config.HuyaConfig,error) {
	if s==nil||s.manager==nil{return config.HuyaConfig{},errors.New("虎牙设置服务不可用")}
	latest,err:=config.LoadTyped[config.HuyaConfig](s.manager,"huya.json",func(v config.HuyaConfig)error{return v.Validate()})
	if err!=nil{return config.HuyaConfig{},err}
	next:=latest
	next.RoomID,err=config.NormalizeHuyaRoomID(roomID)
	if err!=nil{return config.HuyaConfig{},err}
	if err:=next.Validate();err!=nil{return config.HuyaConfig{},err}
	if err:=config.SaveTyped(s.manager,"huya.json",next,func(v config.HuyaConfig)error{return v.Validate()});err!=nil{return config.HuyaConfig{},fmt.Errorf("保存虎牙设置失败：%w",err)}
	s.current=next
	return next,nil
}
