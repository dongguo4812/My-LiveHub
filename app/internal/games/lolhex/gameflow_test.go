package lolhex

import "testing"

func TestHexGameflowTrackerClearsOncePerStateOneEntry(t *testing.T) {
	tracker := &hexGameflowTracker{}
	if !tracker.ShouldClear(true, 1, "player#tag", "Matchmaking") {
		t.Fatal("first state-1 entry must clear previous match cards")
	}
	if tracker.ShouldClear(true, 1, "player#tag", "ReadyCheck") {
		t.Fatal("state-1 phase changes must not repeat cleanup")
	}
	if tracker.ShouldClear(true, 1, "player#tag", "ChampSelect") {
		t.Fatal("state-1 phase changes must not repeat cleanup")
	}
	if tracker.ShouldClear(true, 1, "player#tag", "InProgress") {
		t.Fatal("state 2 must not clear cards")
	}
	if !tracker.ShouldClear(true, 1, "player#tag", "Matchmaking") {
		t.Fatal("re-entering state 1 must start a new cleanup cycle")
	}
}

func TestHexGameflowTrackerResetsOnLCUSessionAndAccountChanges(t *testing.T) {
	tracker := &hexGameflowTracker{}
	if !tracker.ShouldClear(true, 1, "player#tag", "ChampSelect") {
		t.Fatal("initial session must clear")
	}
	if tracker.ShouldClear(true, 1, "player#tag", "ReadyCheck") {
		t.Fatal("same session must not clear twice")
	}
	if !tracker.ShouldClear(true, 2, "player#tag", "ReadyCheck") {
		t.Fatal("new LCU session must clear even when phase is unchanged")
	}
	if !tracker.ShouldClear(true, 2, "another#tag", "ReadyCheck") {
		t.Fatal("account change must start a new cleanup cycle")
	}
	tracker.ShouldClear(false, 0, "", "")
	if !tracker.ShouldClear(true, 2, "another#tag", "ReadyCheck") {
		t.Fatal("reconnecting after LCU loss must start a new cleanup cycle")
	}
}

func TestHexGameflowTrackerRetriesFailedCleanup(t *testing.T) {
	tracker := &hexGameflowTracker{}
	if !tracker.ShouldClear(true, 1, "player#tag", "Matchmaking") {
		t.Fatal("initial state-1 entry must request cleanup")
	}
	tracker.RetryCleanup()
	if !tracker.ShouldClear(true, 1, "player#tag", "ReadyCheck") {
		t.Fatal("failed cleanup must be retried while remaining in state 1")
	}
}
