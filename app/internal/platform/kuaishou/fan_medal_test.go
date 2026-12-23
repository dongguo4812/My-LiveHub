package kuaishou

import (
	"context"
	"testing"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

func TestResolveFanMedalRequiresCurrentRoomAndConnectedOwner(t *testing.T) {
	adapter := &Adapter{roomID: "12345", ownerPlatformID: "anchor-9", runCancel: func() {}}
	event := eventstream.Event{
		PlatformID: "kuaishou", Source: "live", Type: "danmaku",
		RoomID: 12345, PlatformUserID: "viewer-1", FanMedalLevel: 8,
	}
	evidence, err := adapter.ResolveFanMedal(context.Background(), event)
	if err != nil { t.Fatalf("ResolveFanMedal() error = %v", err) }
	if !evidence.Verified || !evidence.Present || evidence.Level != 8 || evidence.OwnerID != "anchor-9" {
		t.Fatalf("unexpected evidence: %+v", evidence)
	}

	event.RoomID = 54321
	if _, err := adapter.ResolveFanMedal(context.Background(), event); err == nil {
		t.Fatal("event from another room must be rejected")
	}
	event.RoomID = 12345
	adapter.runCancel = nil
	if _, err := adapter.ResolveFanMedal(context.Background(), event); err == nil {
		t.Fatal("disconnected adapter must not verify medal evidence")
	}
}

func TestResolveFanMedalDoesNotPromoteMissingLevel(t *testing.T) {
	adapter := &Adapter{roomID: "12345", ownerPlatformID: "anchor-9", runCancel: func() {}}
	event := eventstream.Event{PlatformID:"kuaishou", Source:"live", Type:"danmaku", RoomID:12345, PlatformUserID:"viewer-1"}
	evidence, err := adapter.ResolveFanMedal(context.Background(), event)
	if err != nil { t.Fatalf("ResolveFanMedal() error = %v", err) }
	if evidence.Verified || evidence.Present || evidence.Level != 0 {
		t.Fatalf("missing medal level must remain unknown: %+v", evidence)
	}
}
