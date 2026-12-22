package config

import (
	"fmt"
	"net/url"
	"strings"
)

type KuaishouConfig struct {
	RoomID string `json:"room_id"`
	AutoCaptureEnabled bool `json:"auto_capture_enabled"`
}

func DefaultKuaishouConfig() KuaishouConfig { return KuaishouConfig{} }

func (c KuaishouConfig) Validate() error {
	if strings.TrimSpace(c.RoomID)=="" { return nil }
	if _,err:=NormalizeKuaishouRoomID(c.RoomID);err!=nil{return err}
	return nil
}

func NormalizeKuaishouRoomID(value string)(string,error){
	value=strings.TrimSpace(value)
	if value=="" { return "",nil }
	if strings.Contains(value,"://") {
		u,err:=url.Parse(value)
		if err!=nil || (u.Scheme!="https" && u.Scheme!="http") || u.User!=nil { return "",fmt.Errorf("快手直播间链接无效") }
		host:=strings.ToLower(u.Hostname())
		if host!="live.kuaishou.com" && host!="v.kuaishou.com" { return "",fmt.Errorf("仅支持快手直播间链接") }
		if host=="v.kuaishou.com" { return "",fmt.Errorf("请先打开快手短链接，复制最终直播间地址") }
		parts:=strings.Split(strings.Trim(u.Path,"/"),"/")
		if len(parts)!=2 || parts[0]!="u" { return "",fmt.Errorf("快手直播间链接格式应为 https://live.kuaishou.com/u/{直播间号}") }
		value=parts[1]
	}
	if len(value)>128 { return "",fmt.Errorf("快手直播间号长度无效") }
	for _,r:=range value {
		if !((r>='a'&&r<='z')||(r>='A'&&r<='Z')||(r>='0'&&r<='9')||r=='_'||r=='-') {
			return "",fmt.Errorf("快手直播间号只能包含字母、数字、下划线和连字符")
		}
	}
	return value,nil
}
