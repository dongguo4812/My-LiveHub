package desktop

import (
	"testing"
	"github.com/dongguo4812/My-LiveHub/app/internal/config"
 eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

func TestVideoQueueHasVideoChecksCurrentAndPendingBV(t *testing.T) {
	service := &VideoQueueService{
		current: &VideoQueueItem{BVID:"BV1abcdefghij"},
		queue: []VideoQueueItem{{BVID:"BV2abcdefghij"}},
	}
	if !service.hasVideoLocked("BV1abcdefghij") { t.Fatal("current BV was not detected") }
	if !service.hasVideoLocked("BV2abcdefghij") { t.Fatal("queued BV was not detected") }
	if service.hasVideoLocked("BV3abcdefghij") { t.Fatal("unrelated BV was marked duplicate") }
	if !service.hasVideoLocked("bv1ABCDEFGHIJ") { t.Fatal("BV comparison should ignore letter case") }
}

func TestVideoPermissionIsPlatformScoped(t *testing.T) {
	settings := config.DefaultBilibiliConfig()
	settings.VideoRequireFanMedal = true
	settings.VideoFanMedalLevel = 5
	settings.VideoPlatformPermissions = map[string]config.PlatformRequestPermission{
		"kuaishou": {RequireFanMedal: true, FanMedalLevel: 2},
	}
	if got, ok := videoPermissionForPlatform(settings, "bilibili"); !ok || !got.RequireFanMedal || got.FanMedalLevel != 5 {
		t.Fatalf("Bilibili video permission = %+v", got)
	}
	if got, ok := videoPermissionForPlatform(settings, "kuaishou"); !ok || !got.RequireFanMedal || got.FanMedalLevel != 2 {
		t.Fatalf("Kuaishou video permission = %+v", got)
	}
	if got, ok := videoPermissionForPlatform(settings, "unknown"); ok || got.RequireFanMedal || got.FanMedalLevel != 0 {
		t.Fatalf("unknown platform inherited video permission: %+v", got)
	}
}

func TestVideoRequestCooldownIsPlatformScoped(t *testing.T) {
	bilibili := videoRequestCooldownKey(eventstream.Event{PlatformID: "bilibili", UserID: 123})
	kuaishou := videoRequestCooldownKey(eventstream.Event{PlatformID: "kuaishou", UserID: 123})
	if bilibili == kuaishou { t.Fatal("same numeric user ID on different platforms shared a cooldown key") }
}
