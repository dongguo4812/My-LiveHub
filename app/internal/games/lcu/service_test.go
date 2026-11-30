package lcu

import "testing"

func TestExtractCredentialsUsesLeagueRemotingToken(t *testing.T) {
	credentials, ok := ExtractCredentials(`"LeagueClientUx.exe" --riotclient-auth-token=wrong --remoting-auth-token=real_token-123 --app-port=54321`)
	if !ok {
		t.Fatal("expected LCU credentials")
	}
	if credentials.Port != 54321 || credentials.Token != "real_token-123" {
		t.Fatalf("unexpected credentials: %+v", credentials)
	}
}

func TestExtractCredentialsRejectsRiotClientTokenOnly(t *testing.T) {
	if _, ok := ExtractCredentials(`RiotClientServices.exe --riotclient-auth-token=not-lcu --app-port=1234`); ok {
		t.Fatal("Riot Client token must not be accepted as LCU credentials")
	}
}

func TestBridgePathAllowlist(t *testing.T) {
	allowed := []string{
		"/lol-patch/v1/game-version",
		"/lol-summoner/v1/current-summoner",
		"/lol-lobby/v2/lobby",
		"/lol-gameflow/v1/gameflow-phase",
		"/lol-match-history/v1/products/lol/player-puuid/matches?begIndex=0&endIndex=20",
		"/lol-game-data/assets/v1/champion-icons/266.png",
	}
	for _, path := range allowed {
		if !bridgePathAllowed(path) {
			t.Errorf("expected allowlisted path: %s", path)
		}
	}
	rejected := []string{
		"/lol-ranked/v1/current-ranked-stats",
		"/lol-match-history/v1/products/lol/../../etc/passwd",
		"/lol-game-data/assets/v1/champion-icons/abc.png",
		"https://example.com/",
		"/lol-client-config/v1/status",
	}
	for _, path := range rejected {
		if bridgePathAllowed(path) {
			t.Errorf("unexpectedly allowlisted path: %s", path)
		}
	}
}

func TestValidAPIPathRejectsTraversalAndAbsoluteURLs(t *testing.T) {
	for _, path := range []string{
		"/lol-summoner/v1/current-summoner",
		"/lol-game-queues/v1/queues/1100",
		"/entitlements/v1/token",
		"/client-config/v2/namespace/lol.client_settings",
	} {
		if !validAPIPath(path) {
			t.Errorf("expected valid internal LCU API path: %s", path)
		}
	}
	for _, path := range []string{
		"https://127.0.0.1:2999/lol-summoner/v1/current-summoner",
		"//127.0.0.1/lol-summoner/v1/current-summoner",
		"/lol-summoner/../../etc/passwd",
		"/lol-summoner/%2e%2e/etc/passwd",
		"/lol-summoner/\\..\\etc",
	} {
		if validAPIPath(path) {
			t.Errorf("unexpectedly accepted unsafe LCU API path: %s", path)
		}
	}
}
