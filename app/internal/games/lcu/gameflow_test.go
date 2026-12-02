package lcu

import (
	"testing"
	"time"
)

func TestGameflowSubscribersReceiveOnlyPhaseTransitions(t *testing.T) {
	service := &Service{gameflowSubscribers: make(map[chan GameflowEvent]struct{})}
	events, cancel := service.SubscribeGameflow(2)
	defer cancel()
	service.publishGameflowPhase("Lobby")
	service.publishGameflowPhase("Lobby")
	service.publishGameflowPhase("InProgress")

	first := <-events
	second := <-events
	if first.Previous != "" || first.Phase != "Lobby" || first.At.IsZero() {
		t.Fatalf("unexpected first phase event: %+v", first)
	}
	if second.Previous != "Lobby" || second.Phase != "InProgress" {
		t.Fatalf("unexpected second phase event: %+v", second)
	}
	if service.GameflowPhase() != "InProgress" {
		t.Fatalf("current phase = %q", service.GameflowPhase())
	}
}

func TestGameflowSubscriberDropsOldestEventWhenBufferIsFull(t *testing.T) {
	service := &Service{gameflowSubscribers: make(map[chan GameflowEvent]struct{})}
	events, cancel := service.SubscribeGameflow(1)
	defer cancel()
	service.publishGameflowPhase("Lobby")
	service.publishGameflowPhase("InProgress")
	select {
	case event := <-events:
		if event.Phase != "InProgress" {
			t.Fatalf("buffer retained stale phase event: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no phase event received")
	}
}

func TestGameflowSubscriptionCancellationClosesChannel(t *testing.T) {
	service := &Service{gameflowSubscribers: make(map[chan GameflowEvent]struct{})}
	events, cancel := service.SubscribeGameflow(1)
	cancel()
	if _, ok := <-events; ok {
		t.Fatal("subscription channel should be closed after cancellation")
	}
}

func TestSharedLobbyMemberCountIsCopiedAndCleared(t *testing.T) {
	service:=NewService("")
	count:=3
	service.publishLobbyMemberCount(&count)
	snapshot:=service.Snapshot()
	if snapshot.LobbyMemberCount==nil||*snapshot.LobbyMemberCount!=3 { t.Fatalf("shared lobby count missing: %+v",snapshot) }
	*snapshot.LobbyMemberCount=9
	if got:=service.Snapshot().LobbyMemberCount;got==nil||*got!=3 { t.Fatalf("snapshot mutation escaped into shared state: %v",got) }
	service.publishLobbyMemberCount(nil)
	if got:=service.Snapshot().LobbyMemberCount;got!=nil { t.Fatalf("lobby count was not cleared: %v",*got) }
}

func TestLobbyMemberCountPhaseAndPayload(t *testing.T) {
	if !isLobbyMemberCountPhase("Lobby")||!isLobbyMemberCountPhase("ChampSelect")||isLobbyMemberCountPhase("InProgress") {
		t.Fatal("lobby member count phase classification is incorrect")
	}
	count,valid:=parseLobbyMemberCount([]byte(`{"members":[{},{}]}`))
	if !valid||count==nil||*count!=2 { t.Fatalf("parsed lobby member count = %v, %v",count,valid) }
	count,valid=parseLobbyMemberCount([]byte(`{"members":[]}`))
	if !valid||count!=nil { t.Fatalf("empty lobby count = %v, %v",count,valid) }
	if _,valid=parseLobbyMemberCount([]byte("not json"));valid { t.Fatal("invalid lobby payload was accepted") }
}
