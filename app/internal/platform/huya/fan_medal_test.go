package huya

import (
	"context"
	"testing"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

func TestResolveFanMedalRequiresCurrentRoomAndConnectedOwner(t *testing.T) {
	adapter := &Adapter{roomID: "67890", ownerUID: 987654321, cancel: func() {}}
	event := eventstream.Event{
		PlatformID: "huya", Source: "live", Type: "danmaku",
		RoomID: 67890, PlatformUserID: "123456", FanMedalName: "测试主播粉丝牌", FanMedalLevel: 13,
	}
	evidence, err := adapter.ResolveFanMedal(context.Background(), event)
	if err != nil { t.Fatalf("ResolveFanMedal() error = %v", err) }
	if !evidence.Verified || !evidence.Present || evidence.Level != 13 || evidence.OwnerID != "987654321" {
		t.Fatalf("unexpected evidence: %+v", evidence)
	}

	event.RoomID = 67891
	if _, err := adapter.ResolveFanMedal(context.Background(), event); err == nil {
		t.Fatal("event from another room must be rejected")
	}
	event.RoomID = 67890
	adapter.cancel = nil
	if _, err := adapter.ResolveFanMedal(context.Background(), event); err == nil {
		t.Fatal("disconnected adapter must not verify medal evidence")
	}
}

func TestResolveFanMedalDoesNotPromoteMissingDecoration(t *testing.T) {
	adapter := &Adapter{roomID: "67890", ownerUID: 987654321, cancel: func() {}}
	event := eventstream.Event{PlatformID:"huya", Source:"live", Type:"danmaku", RoomID:67890, PlatformUserID:"123456"}
	evidence, err := adapter.ResolveFanMedal(context.Background(), event)
	if err != nil { t.Fatalf("ResolveFanMedal() error = %v", err) }
	if evidence.Verified || evidence.Present || evidence.Level != 0 {
		t.Fatalf("missing decoration must remain unknown: %+v", evidence)
	}
}
