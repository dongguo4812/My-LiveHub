package lcu

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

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

func TestCleanClientLogDecodesUTF16LEAndBE(t *testing.T) {
	line := "--remoting-auth-token=token-123 --app-port=4908"
	for name, order := range map[string]binary.ByteOrder{"little": binary.LittleEndian, "big": binary.BigEndian} {
		raw := []byte{}
		if name == "little" { raw = append(raw, 0xFF, 0xFE) } else { raw = append(raw, 0xFE, 0xFF) }
		for _, r := range line { pair := make([]byte, 2); order.PutUint16(pair, uint16(r)); raw = append(raw, pair...) }
		if got := cleanClientLog(raw); got != line { t.Fatalf("%s-endian decode = %q, want %q", name, got, line) }
	}
}

func TestReadClientLogCredentialsUsesNewestLogAndLatestLine(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "LeagueClient")
	nestedDir := filepath.Join(dir, "Logs", "LeagueClient Logs")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil { t.Fatal(err) }
	old := filepath.Join(dir, "LeagueClientUx-old.log")
	newest := filepath.Join(nestedDir, "LeagueClientUx-new.log")
	logsDir := filepath.Join(root, "Logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil { t.Fatal(err) }
	unrelated := filepath.Join(logsDir, "TFTTencentClient.log")
	if err := os.WriteFile(old, []byte("--remoting-auth-token=old-token --app-port=4001\n"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(newest, []byte("--remoting-auth-token=older-in-session --app-port=4002\n--remoting-auth-token=current-token --app-port=4908\n"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(unrelated, []byte("--remoting-auth-token=wrong-token --app-port=4999\n"), 0o600); err != nil { t.Fatal(err) }
	now := time.Now()
	if err := os.Chtimes(old, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil { t.Fatal(err) }
	if err := os.Chtimes(newest, now, now); err != nil { t.Fatal(err) }
	if err := os.Chtimes(unrelated, now.Add(time.Minute), now.Add(time.Minute)); err != nil { t.Fatal(err) }
	got := readClientLogCredentials([]string{root})
	if len(got) != 2 { t.Fatalf("expected credentials from both logs, got %d", len(got)) }
	if got[0].Token != "current-token" || got[0].Port != 4908 { t.Fatalf("newest session line not preferred: %+v", got[0]) }
	if got[1].Token != "old-token" { t.Fatalf("older log order changed: %+v", got[1]) }
}

func TestParseProcessPortOnlyUsesLeagueClientUx(t *testing.T) {
	raw := []byte(`[
		{"Name":"RiotClientServices.exe","ProcessId":10,"CommandLine":"--app-port=10135"},
		{"Name":"LeagueClientUx.exe","ProcessId":20,"CommandLine":"--app-port=3131"}
	]`)
	port, ok := parseProcessPort(raw)
	if !ok || port != 3131 {
		t.Fatalf("expected current LeagueClientUx port 3131, got port=%d ok=%v", port, ok)
	}
}

func TestReadClientLogCredentialsFiltersByCurrentProcessPort(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "LeagueClient")
	if err := os.MkdirAll(dir, 0o755); err != nil { t.Fatal(err) }
	logPath := filepath.Join(dir, "LeagueClientUx-current.log")
	content := "--remoting-auth-token=stale-token --app-port=10135\n--remoting-auth-token=current-token --app-port=3131\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil { t.Fatal(err) }
	got := readClientLogCredentialsForPort([]string{root}, 3131)
	if len(got) != 1 || got[0].Port != 3131 || got[0].Token != "current-token" {
		t.Fatalf("expected only credentials matching active process port 3131, got %+v", got)
	}
}

func TestParseProcessCredentialsOnlyUsesLeagueClientUx(t *testing.T) {
	raw := []byte(`[
		{"Name":"RiotClientServices.exe","ProcessId":10,"CommandLine":"--remoting-auth-token=stale --app-port=10135"},
		{"Name":"LeagueClientUx.exe","ProcessId":20,"CommandLine":""}
	]`)
	if _, ok := parseProcessCredentials(raw); ok {
		t.Fatal("must not treat Riot Client process arguments as League LCU credentials")
	}
}

func TestProcessDetectionKeepsLeagueAndTFTSeparate(t *testing.T) {
	raw := []byte(`[
		{"Name":"RiotClientServices.exe","ProcessId":10},
		{"Name":"TFTTencentClient-Win64-Shipping.exe","ProcessId":30}
	]`)
	if hasProcessRecord(raw) {
		t.Fatal("Riot Client or TFT game process must not be mistaken for LeagueClientUx")
	}
	if !hasTFTGameProcessRecord(raw) {
		t.Fatal("expected Unreal TFT game process to be detected independently")
	}

	withLeague := []byte(`[
		{"Name":"RiotClientServices.exe","ProcessId":10},
		{"Name":"LeagueClientUx.exe","ProcessId":20}
	]`)
	if !hasProcessRecord(withLeague) {
		t.Fatal("expected LeagueClientUx to be detected")
	}
	if hasTFTGameProcessRecord(withLeague) {
		t.Fatal("LeagueClientUx must not be mistaken for the TFT game process")
	}
}

func TestReadClientLogCredentialsIgnoresLogsFromPreviousClientSession(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "LeagueClient")
	if err := os.MkdirAll(dir, 0o755); err != nil { t.Fatal(err) }
	old := filepath.Join(dir, "LeagueClientUx-2026-11-30T15-39-26_12036_24840.log")
	current := filepath.Join(dir, "LeagueClientUx-2026-12-01T07-00-00_12036_24840.log")
	if err := os.WriteFile(old, []byte("--remoting-auth-token=old-token --app-port=10135\n"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(current, []byte("--remoting-auth-token=current-token --app-port=23456\n"), 0o600); err != nil { t.Fatal(err) }
	start, err := time.ParseInLocation("2006-01-02T15-04-05", "2026-12-01T07-00-00", time.Local)
	if err != nil { t.Fatal(err) }
	got := readClientLogCredentialsForProcess([]string{root}, start)
	if len(got) != 2 || got[0].Port != 23456 || got[0].Token != "current-token" {
		t.Fatalf("expected current-session credentials first and older credentials as fallback, got %+v", got)
	}
	if got[1].Port != 10135 || got[1].Token != "old-token" {
		t.Fatalf("expected older log credentials to remain as validation-only fallback, got %+v", got)
	}
}

func TestRiotClientAndLeagueCredentialsStaySeparate(t *testing.T) {
	line := "RiotClientServices.exe --riotclient-auth-token=riot-token --riotclient-app-port=4810 --remoting-auth-token=lcu-token --app-port=4908"
	riot, ok := extractRiotClientCredentials(line)
	if !ok || riot.Port != 4810 || riot.Token != "riot-token" { t.Fatalf("unexpected Riot Client credentials: %+v", riot) }
	league, ok := ExtractCredentials(line)
	if !ok || league.Port != 4908 || league.Token != "lcu-token" { t.Fatalf("unexpected League LCU credentials: %+v", league) }
	if parsed, ok := parseProcessRiotClientCredentials([]byte(`{"ProcessId":1,"CommandLine":"RiotClientServices.exe --riotclient-auth-token=riot-token --riotclient-app-port=4810"}`)); !ok || parsed.Token != "riot-token" { t.Fatalf("Riot process command line not parsed: %+v", parsed) }
}

func TestServiceSeparatesRiotClientAndLeagueLCUAuthentication(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "riot" {
			t.Errorf("missing expected Basic authentication for %s", r.URL.Path)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/riotclient/region-locale":
			if password != "riot-client-secret" { t.Errorf("Riot Client endpoint received the wrong session token") }
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"region":"TENCENT","locale":"zh_CN"}`))
		case "/lol-summoner/v1/current-summoner":
			if password != "league-lcu-secret" { t.Errorf("League LCU endpoint received the wrong session token") }
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"puuid":"test-puuid"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil { t.Fatal(err) }
	port, err := strconv.Atoi(parsed.Port())
	if err != nil { t.Fatal(err) }
	service := &Service{
		client: server.Client(),
		credentials: Credentials{Port: port, Token: "league-lcu-secret"},
		riotClientCredentials: RiotClientCredentials{Port: port, Token: "riot-client-secret"},
	}
	riotResult, err := service.GetRiotClient(context.Background(), "/riotclient/region-locale")
	if err != nil || riotResult.Status != http.StatusOK { t.Fatalf("Riot Client request failed: status=%d err=%v", riotResult.Status, err) }
	lcuResult, err := service.Get(context.Background(), "/lol-summoner/v1/current-summoner")
	if err != nil || lcuResult.Status != http.StatusOK { t.Fatalf("League LCU request failed: status=%d err=%v", lcuResult.Status, err) }
	if _, err := service.Get(context.Background(), "/riotclient/region-locale"); err == nil {
		t.Fatal("League LCU connection must not be allowed to call Riot Client API")
	}
}


func TestValidateCredentialsDetailedReportsHTTPStatusWithoutToken(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil { t.Fatal(err) }
	port, err := strconv.Atoi(parsed.Port())
	if err != nil { t.Fatal(err) }

	err = validateCredentialsDetailed(server.Client(), Credentials{Port: port, Token: "must-never-appear-in-error"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("expected HTTP 401 diagnostic, got %v", err)
	}
	if strings.Contains(err.Error(), "must-never-appear-in-error") {
		t.Fatal("diagnostic must never expose the authentication token")
	}
}

func TestValidateCredentialsDetailedReportsMissingPUUID(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"gameName":"Player"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil { t.Fatal(err) }
	port, err := strconv.Atoi(parsed.Port())
	if err != nil { t.Fatal(err) }

	err = validateCredentialsDetailed(server.Client(), Credentials{Port: port, Token: "test-token"})
	if err == nil || !strings.Contains(err.Error(), "没有 puuid") {
		t.Fatalf("expected missing puuid diagnostic, got %v", err)
	}
}


func TestReadLatestClientLogCredentialsDoesNotFallBackToOlderSession(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "LeagueClient")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldLog := filepath.Join(dir, "LeagueClientUx-2026-11-30T15-39-26_old.log")
	latestLog := filepath.Join(dir, "LeagueClientUx-2026-12-01T07-00-00_current.log")
	if err := os.WriteFile(oldLog, []byte("--remoting-auth-token=old-token --app-port=10135\\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(latestLog, []byte("current LeagueClientUx session has not emitted credentials yet\\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(oldLog, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(latestLog, now, now); err != nil {
		t.Fatal(err)
	}
	if got := readLatestClientLogCredentials([]string{root}); len(got) != 0 {
		t.Fatalf("must not fall back to credentials from an older session: %+v", got)
	}
}


func TestGameflowPhaseIsRepublishedAfterSessionReset(t *testing.T) {
	service := NewService("")
	events, cancel := service.SubscribeGameflow(4)
	defer cancel()
	service.publishGameflowPhase("InProgress")
	first := <-events
	if first.Phase != "InProgress" {
		t.Fatalf("initial phase event = %+v", first)
	}
	service.mu.Lock()
	service.gameflowPhase = ""
	service.mu.Unlock()
	service.publishGameflowPhase("InProgress")
	second := <-events
	if second.Phase != "InProgress" || second.Previous != "" {
		t.Fatalf("phase was not republished for the new session: %+v", second)
	}
}
