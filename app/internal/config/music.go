package config

import (
	"fmt"
	"math"
	"strings"
)

const CurrentMusicConfigVersion = 18

type MusicConfig struct {
	ConfigVersion  int    `json:"config_version"`
	Volume float64 `json:"volume"`
	LoudnessNormalization bool `json:"loudness_normalization"`
	Enabled        bool   `json:"enabled"`
	CommandEnabled bool   `json:"command_enabled"`
	CommandPrefix  string `json:"command_prefix"`
	SkipCommandEnabled bool `json:"skip_command_enabled"`
	SkipCommand string `json:"skip_command"`
	QueueCapacity  int    `json:"queue_capacity"`
	RequestCooldownSeconds int `json:"request_cooldown_seconds"`
	QueueDisplayCount int `json:"queue_display_count"`
	PlaylistPlaybackMode string `json:"playlist_playback_mode"`
	EnabledSearchSources []string `json:"enabled_search_sources"`
	RequireFanMedal bool `json:"require_fan_medal"`
	FanMedalLevel int `json:"fan_medal_level"`
	PlatformPermissions map[string]PlatformRequestPermission `json:"platform_permissions,omitempty"`
}

func DefaultMusicConfig() MusicConfig {
	return MusicConfig{
		ConfigVersion: CurrentMusicConfigVersion,
		Volume: 1,
		LoudnessNormalization: false,
		Enabled: true,
		CommandEnabled: true,
		CommandPrefix: "点歌",
		SkipCommandEnabled: true,
		SkipCommand: "切歌",
		QueueCapacity: 100,
		RequestCooldownSeconds: 0,
		QueueDisplayCount: 5,
		PlaylistPlaybackMode: "sequential",
		FanMedalLevel: 1,
		PlatformPermissions: map[string]PlatformRequestPermission{"bilibili": {RequireFanMedal: false, FanMedalLevel: 1}, "kuaishou": {RequireFanMedal: false, FanMedalLevel: 1}},
		EnabledSearchSources: []string{"tx", "kw", "kg", "wy", "mg"},
	}
}

func (c MusicConfig) Validate() error {
	if c.ConfigVersion != CurrentMusicConfigVersion {
		return fmt.Errorf("unsupported music configuration version %d", c.ConfigVersion)
	}
	if math.IsNaN(c.Volume) || math.IsInf(c.Volume, 0) || c.Volume < 0 || c.Volume > 1 { return fmt.Errorf("music volume must be between 0 and 1") }
	if strings.TrimSpace(c.CommandPrefix) == "" {
		return fmt.Errorf("music command prefix is required")
	}
	if len([]rune(c.CommandPrefix)) > 16 {
		return fmt.Errorf("music command prefix is too long")
	}
	if c.SkipCommandEnabled && strings.TrimSpace(c.SkipCommand) == "" { return fmt.Errorf("music skip command is required") }
	if len([]rune(c.SkipCommand)) > 16 { return fmt.Errorf("music skip command is too long") }
	if c.PlaylistPlaybackMode != "sequential" && c.PlaylistPlaybackMode != "loop" && c.PlaylistPlaybackMode != "random" { return fmt.Errorf("不支持的歌单播放模式：%s", c.PlaylistPlaybackMode) }
	if c.RequireFanMedal && (c.FanMedalLevel < 1 || c.FanMedalLevel > 120) { return fmt.Errorf("音乐点播粉丝勋章等级必须在 1 到 120 之间") }
	for platform, permission := range c.PlatformPermissions { if err := permission.Validate("点歌 "+platform); err != nil { return err } }
	if c.RequestCooldownSeconds < 0 || c.RequestCooldownSeconds > 86400 { return fmt.Errorf("普通观众点播冷却时间必须在 0 到 86400 秒之间") }
	if c.QueueCapacity < 1 || c.QueueCapacity > 1000 {
		return fmt.Errorf("music queue capacity must be between 1 and 1000")
	}
	if c.QueueDisplayCount < 1 || c.QueueDisplayCount > 1000 {
		return fmt.Errorf("music queue display count must be between 1 and 1000")
	}
	seenSources := make(map[string]bool, len(c.EnabledSearchSources))
	for _, source := range c.EnabledSearchSources {
		if source != "tx" && source != "kw" && source != "kg" && source != "wy" && source != "mg" { return fmt.Errorf("不支持的音乐搜索来源：%s", source) }
		if seenSources[source] { return fmt.Errorf("音乐搜索来源不能重复：%s", source) }
		seenSources[source] = true
	}
	return nil
}

func LoadMusicConfig(m *Manager) (MusicConfig, error) {
	return LoadTyped[MusicConfig](m, "music.json", func(c MusicConfig) error {
		return c.Validate()
	})
}
