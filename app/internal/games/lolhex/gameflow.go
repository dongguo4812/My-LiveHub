package lolhex

type hexGameflowTracker struct {
	sessionGeneration uint64
	account            string
	hasSession         bool
	monitorState       string
	cleanupCompleted   bool
}

// ShouldClear mirrors the legacy lifecycle contract: each new LCU session or
// account starts a fresh cleanup cycle, and entering state 1 clears only once.
func (t *hexGameflowTracker) ShouldClear(available bool, generation uint64, account, phase string) bool {
	if t == nil {
		return false
	}
	if !available {
		t.sessionGeneration = 0
		t.account = ""
		t.hasSession = false
		t.monitorState = ""
		t.cleanupCompleted = false
		return false
	}
	if !t.hasSession || t.sessionGeneration != generation || t.account != account {
		t.sessionGeneration = generation
		t.account = account
		t.hasSession = true
		t.monitorState = ""
		t.cleanupCompleted = false
	}
	if phase == "" {
		return false
	}
	state := "state2"
	switch phase {
	case "Matchmaking", "ReadyCheck", "ChampSelect":
		state = "state1"
	}
	if state != t.monitorState {
		t.cleanupCompleted = false
	}
	t.monitorState = state
	if state == "state1" && !t.cleanupCompleted {
		t.cleanupCompleted = true
		return true
	}
	return false
}

func (t *hexGameflowTracker) RetryCleanup() {
	if t != nil {
		t.cleanupCompleted = false
	}
}


type matchGameflowTracker struct {
	sessionGeneration uint64
	account            string
	hasSession         bool
	wasGaming          bool
}

// Observe detects a real exit from a game without treating an LCU reconnect,
// account switch, or transient empty phase as a completed match.
func (t *matchGameflowTracker) Observe(available bool, generation uint64, account, phase string) bool {
	if t == nil {
		return false
	}
	if !available {
		t.sessionGeneration = 0
		t.account = ""
		t.hasSession = false
		t.wasGaming = false
		return false
	}
	if !t.hasSession || t.sessionGeneration != generation || t.account != account {
		t.sessionGeneration = generation
		t.account = account
		t.hasSession = true
		t.wasGaming = isGamingPhase(phase)
		return false
	}
	if phase == "" {
		return false
	}
	currentGaming := isGamingPhase(phase)
	leftGame := t.wasGaming && !currentGaming
	t.wasGaming = currentGaming
	return leftGame
}


func (t *matchGameflowTracker) ObserveEvent(available bool, generation uint64, account, eventPhase, currentPhase string) bool {
	if t == nil {
		return false
	}
	if !available || !t.hasSession || t.sessionGeneration != generation || t.account != account {
		return t.Observe(available, generation, account, currentPhase)
	}
	return t.Observe(true, generation, account, eventPhase)
}
