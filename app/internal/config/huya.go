package config

import (
	"fmt"
	"net/url"
	"strings"
)

type HuyaConfig struct {
	RoomID string `json:"room_id"`
}

func DefaultHuyaConfig() HuyaConfig { return HuyaConfig{} }

func (c HuyaConfig) Validate() error {
	_, err := NormalizeHuyaRoomID(c.RoomID)
	return err
}

func NormalizeHuyaRoomID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" { return "", nil }
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return "", fmt.Errorf("虎牙直播间链接无效")
		}
		host := strings.ToLower(u.Hostname())
		if host != "huya.com" && host != "www.huya.com" && host != "m.huya.com" {
			return "", fmt.Errorf("仅支持虎牙直播间链接")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 1 || parts[0] == "" { return "", fmt.Errorf("虎牙直播间链接格式应为 https://www.huya.com/{房间号}") }
		value = parts[0]
	}
	if len(value) > 32 { return "", fmt.Errorf("虎牙直播间号长度无效") }
	for _, r := range value {
		if r < '0' || r > '9' { return "", fmt.Errorf("虎牙直播间号只能填写数字或虎牙直播间链接") }
	}
	if value == "0" { return "", fmt.Errorf("虎牙直播间号无效") }
	return value, nil
}
