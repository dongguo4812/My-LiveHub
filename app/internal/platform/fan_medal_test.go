package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/events"
)

func testMedalEvent() events.Event {
	return events.Event{PlatformID: "kuaishou", RoomID: 88, UserID: 1001, PlatformUserID: "1001", Source: "live"}
}

func testMedalProvider(evidence FanMedalEvidence, err error) FanMedalProvider {
	return FanMedalProviderFunc(func(context.Context, events.Event) (FanMedalEvidence, error) {
		return evidence, err
	})
}

func TestFanMedalAuthorizerRequiresVerifiedRoomScopedEvidence(t *testing.T) {
	event := testMedalEvent()
	base := FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", OwnerID: "broadcaster-9", Present: true, Verified: true, Level: 8}

	tests := []struct {
		name string
		evidence FanMedalEvidence
		providerErr error
		wantErr bool
		wantLevel int
	}{
		{name: "verified medal passes", evidence: base, wantLevel: 8},
		{name: "unknown evidence denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", OwnerID: "broadcaster-9", Present: true, Level: 8}, wantErr: true},
		{name: "missing medal denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", OwnerID: "broadcaster-9", Verified: true}, wantErr: true},
		{name: "wrong room denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 89, UserID: "1001", OwnerID: "broadcaster-9", Present: true, Verified: true, Level: 8}, wantErr: true},
		{name: "wrong platform denied", evidence: FanMedalEvidence{PlatformID: "bilibili", RoomID: 88, UserID: "1001", OwnerID: "broadcaster-9", Present: true, Verified: true, Level: 8}, wantErr: true},
		{name: "wrong user denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1002", OwnerID: "broadcaster-9", Present: true, Verified: true, Level: 8}, wantErr: true},
		{name: "missing owner denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", Present: true, Verified: true, Level: 8}, wantErr: true},
		{name: "zero owner denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", OwnerID: "0", Present: true, Verified: true, Level: 8}, wantErr: true},
		{name: "low level denied", evidence: FanMedalEvidence{PlatformID: "kuaishou", RoomID: 88, UserID: "1001", OwnerID: "broadcaster-9", Present: true, Verified: true, Level: 3}, wantErr: true, wantLevel: 3},
		{name: "provider error denied", evidence: base, providerErr: errors.New("offline"), wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := NewFanMedalAuthorizer(map[string]FanMedalProvider{"kuaishou": testMedalProvider(test.evidence, test.providerErr)})
			level, err := engine.Authorize(context.Background(), event, true, 5)
			if (err != nil) != test.wantErr { t.Fatalf("Authorize() error = %v, wantErr %v", err, test.wantErr) }
			if level != test.wantLevel { t.Fatalf("Authorize() level = %d, want %d", level, test.wantLevel) }
		})
	}
}

func TestFanMedalAuthorizerOnlyRoomOwnerBypasses(t *testing.T) {
	engine := NewFanMedalAuthorizer(nil)
	event := testMedalEvent()
	event.IsModerator = true
	if _, err := engine.Authorize(context.Background(), event, true, 1); err == nil {
		t.Fatal("moderator without medal evidence must be denied")
	}
	event.IsRoomOwner = true
	if _, err := engine.Authorize(context.Background(), event, true, 120); err != nil {
		t.Fatalf("room owner should bypass medal checks: %v", err)
	}
	event.Source = "simulation"
	if _, err := engine.Authorize(context.Background(), event, true, 1); err == nil {
		t.Fatal("simulated room-owner event must not bypass medal verification")
	}
}

func TestFanMedalAuthorizerDisabledPolicyAndSimulation(t *testing.T) {
	engine := NewFanMedalAuthorizer(nil)
	event := testMedalEvent()
	if _, err := engine.Authorize(context.Background(), event, false, 0); err != nil {
		t.Fatalf("disabled policy should not require medal evidence: %v", err)
	}
	event.Source = "simulation"
	if _, err := engine.Authorize(context.Background(), event, true, 1); err == nil {
		t.Fatal("simulation event must not grant medal eligibility")
	}
}
