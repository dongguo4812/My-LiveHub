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


func TestMatchGameflowTrackerIgnoresReconnectAndAccountSwitch(t *testing.T) {
	tracker := &matchGameflowTracker{}
	if tracker.Observe(true, 1, "player#tag", "InProgress") {
		t.Fatal("initial in-game observation is not a game exit")
	}
	if tracker.Observe(false, 1, "player#tag", "") {
		t.Fatal("LCU disconnect must not be treated as game exit")
	}
	if tracker.Observe(true, 2, "player#tag", "Lobby") {
		t.Fatal("reconnecting into the lobby must not trigger a false game exit")
	}
	if tracker.Observe(true, 2, "another#tag", "Lobby") {
		t.Fatal("account switch must not trigger a false game exit")
	}
}

func TestMatchGameflowTrackerDetectsExitAndIgnoresEmptyPhase(t *testing.T) {
	tracker := &matchGameflowTracker{}
	tracker.Observe(true, 1, "player#tag", "InProgress")
	if tracker.Observe(true, 1, "player#tag", "") {
		t.Fatal("transient empty phase must not be treated as game exit")
	}
	if !tracker.Observe(true, 1, "player#tag", "Lobby") {
		t.Fatal("transition from in-game to lobby must trigger post-game refresh")
	}
	if tracker.Observe(true, 1, "player#tag", "Lobby") {
		t.Fatal("same non-game phase must not trigger a second refresh")
	}
}


func TestMatchGameflowTrackerUsesCurrentPhaseWhenSessionChanges(t *testing.T) {
	tracker := &matchGameflowTracker{}
	tracker.Observe(true, 1, "old#tag", "InProgress")
	if tracker.ObserveEvent(true, 2, "new#tag", "Lobby", "Lobby") {
		t.Fatal("queued event from the previous session must not trigger a game exit")
	}
	if tracker.ObserveEvent(true, 2, "new#tag", "Lobby", "Lobby") {
		t.Fatal("same lobby phase must not trigger a game exit")
	}
	if !tracker.ObserveEvent(true, 2, "new#tag", "Lobby", "InProgress") {
		t.Fatal("same-session event transition must be observed")
	}
}
