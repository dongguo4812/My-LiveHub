package huya

import (
	"testing"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
)

func TestHuyaSimulatorCapabilitiesExposeSupportedEventTypes(t *testing.T) {
	adapter := &Adapter{}
	capabilities := adapter.Capabilities()
	if len(capabilities.SimulatorEvents) != 7 {
		t.Fatalf("Huya simulator event count = %d, want 7: %+v", len(capabilities.SimulatorEvents), capabilities.SimulatorEvents)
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

func buildHuyaV2DanmakuFrame() []byte {
	return buildHuyaV2DanmakuFrameWithFanBadge(-1, -1, 0)
}

func buildHuyaV2DanmakuFrameWithFanBadge(viewType, appID, level int32) []byte {
	var sender tarsWriter
	sender.head(0, tarsStructBegin)
	sender.int64(0, 123456)
	sender.int64(1, 0)
	sender.string(2, "测试用户")
	sender.int32(3, 0)
	sender.head(0, tarsStructEnd)

	var bullet tarsWriter
	bullet.head(6, tarsStructBegin)
	bullet.int32(0, 0xff0000)
	bullet.int32(1, 4)
	bullet.int32(2, 0)
	bullet.int32(3, 1)
	bullet.head(0, tarsStructEnd)

	// URI 1400 payload is the message body itself: userInfo is tag 0,
	// content is tag 3, bullet format is tag 6 and decorations are tag 8.
	var message tarsWriter
	message.data = append(message.data, sender.data...)
	message.string(3, "V2真实弹幕")
	message.data = append(message.data, bullet.data...)
	if viewType >= 0 {
		var badge tarsWriter
		badge.int64(1, 294636272)
		badge.string(3, "楚河")
		badge.int32(4, level)

		var decoration tarsWriter
		decoration.head(0, tarsStructBegin)
		decoration.int32(0, appID)
		decoration.int32(1, viewType)
		decoration.bytes(2, badge.data)
		decoration.head(0, tarsStructEnd)

		message.head(8, tarsList)
		message.int32(0, 1)
		message.data = append(message.data, decoration.data...)
	}

	var item tarsWriter
	item.head(0, tarsStructBegin)
	item.int32(0, 1400)
	item.bytes(1, message.data)
	item.int64(2, 987654)
	item.head(0, tarsStructEnd)

	var items tarsWriter
	items.head(1, tarsList)
	items.int32(0, 1)
	items.data = append(items.data, item.data...)

	// EWSCmdS2C_MsgPushReq_V2 is the root TARS struct body here;
	// its fields are encoded directly, without an extra STRUCT_BEGIN/END.
	var push tarsWriter
	push.string(0, "chat:12345")
	push.data = append(push.data, items.data...)

	var frame tarsWriter
	frame.int32(0, 22) // EWSCmdS2C_MsgPushReq_V2
	frame.bytes(1, push.data)
	return frame.data
}

func TestHuyaAdapterHandlesV2DanmakuPush(t *testing.T) {
	buffer := eventstream.NewBuffer()
	adapter := &Adapter{events: buffer, ownerUID: 123456}
	adapter.handleFrame("12345", buildHuyaV2DanmakuFrame())

	got := buffer.Snapshot()
	if len(got) != 1 {
		t.Fatalf("event count = %d, want 1; events=%+v", len(got), got)
	}
	if got[0].PlatformID != "huya" || got[0].Source != "live" || got[0].Type != "danmaku" {
		t.Fatalf("unexpected normalized event: %+v", got[0])
	}
	if got[0].RoomID != 12345 || got[0].UserID != 123456 || got[0].PlatformUserID != "123456" || got[0].UserName != "测试用户" || got[0].Content != "V2真实弹幕" {
		t.Fatalf("V2 danmaku fields were not decoded: %+v", got[0])
	}
	if !got[0].IsRoomOwner {
		t.Fatalf("broadcaster danmaku was not marked as room owner: %+v", got[0])
	}
}

func TestHuyaAdapterExtractsFanBadgeFromDecorationPrefix(t *testing.T) {
	buffer := eventstream.NewBuffer()
	adapter := &Adapter{events: buffer, ownerUID: 654321}
	adapter.handleFrame("12345", buildHuyaV2DanmakuFrameWithFanBadge(0, 10400, 13))

	got := buffer.Snapshot()
	if len(got) != 1 {
		t.Fatalf("event count = %d, want 1; events=%+v", len(got), got)
	}
	if got[0].FanMedalName != "楚河" || got[0].FanMedalLevel != 13 {
		t.Fatalf("fan badge decoration was not decoded: name=%q level=%d event=%+v", got[0].FanMedalName, got[0].FanMedalLevel, got[0])
	}
}

func TestHuyaAdapterIgnoresNonFanBadgeDecorations(t *testing.T) {
	tests := []struct {
		name string
		viewType int32
		appID int32
		level int32
	}{
		{name: "other app", viewType: 0, appID: 10000, level: 13},
		{name: "other view", viewType: 1, appID: 10400, level: 13},
		{name: "zero level", viewType: 0, appID: 10400, level: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buffer := eventstream.NewBuffer()
			adapter := &Adapter{events: buffer, ownerUID: 654321}
			adapter.handleFrame("12345", buildHuyaV2DanmakuFrameWithFanBadge(test.viewType, test.appID, test.level))
			got := buffer.Snapshot()
			if len(got) != 1 {
				t.Fatalf("event count = %d, want 1; events=%+v", len(got), got)
			}
			if got[0].FanMedalLevel != 0 || got[0].FanMedalName != "" {
				t.Fatalf("non-fan or invalid badge decoration was accepted: %+v", got[0])
			}
		})
	}
}

func TestHuyaAdapterDoesNotMarkViewerAsRoomOwner(t *testing.T) {
	buffer := eventstream.NewBuffer()
	adapter := &Adapter{events: buffer, ownerUID: 654321}
	adapter.handleFrame("12345", buildHuyaV2DanmakuFrame())

	got := buffer.Snapshot()
	if len(got) != 1 {
		t.Fatalf("event count = %d, want 1; events=%+v", len(got), got)
	}
	if got[0].IsRoomOwner {
		t.Fatalf("ordinary viewer was incorrectly marked as room owner: %+v", got[0])
	}
}
