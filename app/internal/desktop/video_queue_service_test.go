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

func TestVideoPermissionIsSharedAcrossPlatforms(t *testing.T) {
	settings := config.DefaultBilibiliConfig()
	settings.VideoRequireFanMedal = true
	settings.VideoFanMedalLevel = 5
	for _, platform := range []string{"bilibili", "kuaishou", "future-platform"} {
		got := videoPermissionForPlatform(settings, platform)
		if !got.RequireFanMedal || got.FanMedalLevel != 5 {
			t.Fatalf("%s video permission = %+v, want the shared setting", platform, got)
		}
	}
}

func TestVideoRequestCooldownIsPlatformScoped(t *testing.T) {
	bilibili := videoRequestCooldownKey(eventstream.Event{PlatformID: "bilibili", UserID: 123})
	kuaishou := videoRequestCooldownKey(eventstream.Event{PlatformID: "kuaishou", UserID: 123})
	if bilibili == kuaishou { t.Fatal("same numeric user ID on different platforms shared a cooldown key") }
}
