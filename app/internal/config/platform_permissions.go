package config

import "fmt"

// PlatformRequestPermission is deliberately scoped to one live platform.
// A missing platform entry never inherits another platform's privileges.
type PlatformRequestPermission struct {
	RequireFanMedal bool `json:"require_fan_medal"`
	FanMedalLevel   int  `json:"fan_medal_level"`
}

func (p PlatformRequestPermission) Validate(name string) error {
	if p.RequireFanMedal && (p.FanMedalLevel < 1 || p.FanMedalLevel > 120) {
		return fmt.Errorf("%s 粉丝牌等级必须在 1 到 120 之间", name)
	}
	return nil
}
