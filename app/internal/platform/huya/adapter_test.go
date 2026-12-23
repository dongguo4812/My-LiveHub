package huya

import (
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
)

func TestHuyaSimulatorCapabilitiesExposeSupportedEventTypes(t *testing.T) {
	adapter := &Adapter{}
	capabilities := adapter.Capabilities()
	if len(capabilities.SimulatorEvents) != 7 {
		t.Fatalf("Huya simulator event count = %d, want 2: %+v", len(capabilities.SimulatorEvents), capabilities.SimulatorEvents)
	}
	want := map[string]string{"danmaku": "弹幕", "gift": "礼物", "guard":"开通守护", "follow":"关注", "like":"点赞", "welcome":"欢迎进场", "share":"分享直播间"}
	for _, item := range capabilities.SimulatorEvents {
		if label, ok := want[item.Type]; !ok || label != item.Label {
			t.Fatalf("unexpected Huya simulator capability: %+v", item)
		}
		delete(want, item.Type)
	}
	if len(want) != 0 {
		t.Fatalf("missing Huya simulator capabilities: %+v", want)
	}
}

var _ platform.CapabilitiesProvider = (*Adapter)(nil)
