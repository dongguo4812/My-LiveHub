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
