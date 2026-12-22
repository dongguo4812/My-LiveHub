package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestDefaultMusicConfigIsValid(t *testing.T) {
	c := DefaultMusicConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.Enabled || !c.CommandEnabled || c.QueueCapacity != 100 || c.QueueDisplayCount != 5 {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestLoadMusicConfigAddsCurrentDefaults(t *testing.T) {
	localDir := t.TempDir()
	defaults, err := json.Marshal(DefaultMusicConfig())
	if err != nil { t.Fatal(err) }
	manager, err := NewManager(fstest.MapFS{"music.json": {Data: defaults}}, localDir)
	if err != nil { t.Fatal(err) }
	local := []byte(`{"config_version":18,"volume":0.42}`)
	if err := os.WriteFile(filepath.Join(localDir, "music.json"), local, 0o600); err != nil { t.Fatal(err) }

	got, err := LoadMusicConfig(manager)
	if err != nil { t.Fatal(err) }
	if got.ConfigVersion != CurrentMusicConfigVersion || got.Volume != 0.42 || got.QueueCapacity != 100 {
		t.Fatalf("unexpected loaded config: %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(localDir, "music.json"))
	if err != nil { t.Fatal(err) }
	var saved MusicConfig
	if err := json.Unmarshal(data, &saved); err != nil { t.Fatal(err) }
	if saved.ConfigVersion != CurrentMusicConfigVersion || saved.QueueCapacity != 100 {
		t.Fatalf("current default fields were not persisted: %+v", saved)
	}
}

func TestLoadMusicConfigRejectsOldVersionWithoutMigration(t *testing.T) {
	localDir := t.TempDir()
	defaults, err := json.Marshal(DefaultMusicConfig())
	if err != nil { t.Fatal(err) }
	manager, err := NewManager(fstest.MapFS{"music.json": {Data: defaults}}, localDir)
	if err != nil { t.Fatal(err) }
	legacy := []byte(`{"config_version":17,"volume":0.42}`)
	configPath := filepath.Join(localDir, "music.json")
	if err := os.WriteFile(configPath, legacy, 0o600); err != nil { t.Fatal(err) }

	if _, err := LoadMusicConfig(manager); err == nil {
		t.Fatal("old config version should be rejected instead of migrated")
	}
	after, err := os.ReadFile(configPath)
	if err != nil { t.Fatal(err) }
	if string(after) != string(legacy) {
		t.Fatalf("rejected config should not be rewritten: %s", after)
	}
}

func TestLoadMusicConfigRejectsRetiredFields(t *testing.T) {
	localDir := t.TempDir()
	defaults, err := json.Marshal(DefaultMusicConfig())
	if err != nil { t.Fatal(err) }
	manager, err := NewManager(fstest.MapFS{"music.json": {Data: defaults}}, localDir)
	if err != nil { t.Fatal(err) }
	legacy := []byte(`{"config_version":18,"search_limit":20}`)
	if err := os.WriteFile(filepath.Join(localDir, "music.json"), legacy, 0o600); err != nil { t.Fatal(err) }
	if _, err := LoadMusicConfig(manager); err == nil {
		t.Fatal("retired fields should be rejected instead of silently removed")
	}
}

func TestMusicConfigQueueDisplayCountValidation(t *testing.T) {
	c := DefaultMusicConfig()
	c.QueueDisplayCount = 0
	if err := c.Validate(); err == nil { t.Fatal("expected zero display count to be rejected") }
	c.QueueDisplayCount = 1000
	if err := c.Validate(); err != nil { t.Fatalf("valid maximum display count rejected: %v", err) }
	c.QueueDisplayCount = 1001
	if err := c.Validate(); err == nil { t.Fatal("expected display count above 1000 to be rejected") }
}

func TestMusicConfigFanMedalLevelValidation(t *testing.T) {
	c := DefaultMusicConfig()
	c.RequireFanMedal = true
	c.FanMedalLevel = 0
	if err := c.Validate(); err == nil { t.Fatal("expected invalid required medal level to be rejected") }
	c.FanMedalLevel = 120
	if err := c.Validate(); err != nil { t.Fatalf("valid maximum medal level rejected: %v", err) }
	c.FanMedalLevel = 121
	if err := c.Validate(); err == nil { t.Fatal("expected medal level above 120 to be rejected") }
}

func TestMusicConfigValidatesSearchSources(t *testing.T) {
	c := DefaultMusicConfig()
	if err := c.Validate(); err != nil { t.Fatalf("defaults should validate: %v", err) }
	c = DefaultMusicConfig()
	c.EnabledSearchSources = []string{"tx", "unknown"}
	if err := c.Validate(); err == nil { t.Fatal("expected unknown search source to be rejected") }
	c = DefaultMusicConfig()
	c.EnabledSearchSources = []string{"tx", "tx"}
	if err := c.Validate(); err == nil { t.Fatal("expected duplicate search source to be rejected") }
}

func TestMusicConfigRequestCooldownValidation(t *testing.T) {
	c := DefaultMusicConfig()
	c.RequestCooldownSeconds = 0
	if err := c.Validate(); err != nil { t.Fatalf("zero should disable cooldown: %v", err) }
	c.RequestCooldownSeconds = 86400
	if err := c.Validate(); err != nil { t.Fatalf("maximum cooldown rejected: %v", err) }
	c.RequestCooldownSeconds = -1
	if err := c.Validate(); err == nil { t.Fatal("negative cooldown should be rejected") }
	c.RequestCooldownSeconds = 86401
	if err := c.Validate(); err == nil { t.Fatal("cooldown above 24 hours should be rejected") }
}

func TestMusicConfigVolumeValidation(t *testing.T) {
	c := DefaultMusicConfig()
	for _, volume := range []float64{0, 0.35, 1} {
		c.Volume = volume
		if err := c.Validate(); err != nil { t.Fatalf("valid volume %v rejected: %v", volume, err) }
	}
	for _, volume := range []float64{-0.01, 1.01, math.NaN(), math.Inf(1)} {
		c.Volume = volume
		if err := c.Validate(); err == nil { t.Errorf("invalid volume %v was accepted", volume) }
	}
}

func TestMusicConfigVolumeSurvivesConfigReload(t *testing.T) {
	localDir := t.TempDir()
	defaults, err := json.Marshal(DefaultMusicConfig())
	if err != nil { t.Fatal(err) }
	manager, err := NewManager(fstest.MapFS{"music.json": {Data: defaults}}, localDir)
	if err != nil { t.Fatal(err) }
	want := DefaultMusicConfig()
	want.Volume = 0.37
	if err := SaveTyped(manager, "music.json", want, func(c MusicConfig) error { return c.Validate() }); err != nil { t.Fatal(err) }
	reloaded, err := LoadMusicConfig(manager)
	if err != nil { t.Fatal(err) }
	if reloaded.Volume != want.Volume { t.Fatalf("reloaded volume = %v, want %v", reloaded.Volume, want.Volume) }
}

func TestMusicConfigRejectsUnsupportedPlaylistPlaybackMode(t *testing.T) {
	value := DefaultMusicConfig()
	value.PlaylistPlaybackMode = "unsupported"
	if err := value.Validate(); err == nil { t.Fatal("unsupported playlist playback mode should be rejected") }
}

func TestMusicConfigValidatesPlatformPermissions(t *testing.T) {
	value := DefaultMusicConfig()
	value.PlatformPermissions = map[string]PlatformRequestPermission{
		"kuaishou": {RequireFanMedal: true, FanMedalLevel: 4},
	}
	if err := value.Validate(); err != nil { t.Fatalf("valid Kuaishou permission rejected: %v", err) }
	value.PlatformPermissions["kuaishou"] = PlatformRequestPermission{RequireFanMedal: true, FanMedalLevel: 0}
	if err := value.Validate(); err == nil { t.Fatal("invalid Kuaishou level was accepted") }
}
