package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/mv"
)

type mvTestCredentialStore struct {
	mu sync.Mutex
	data []byte
}

func (s *mvTestCredentialStore) Save(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append([]byte(nil), data...)
	return nil
}
func (s *mvTestCredentialStore) Load() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) == 0 { return nil, mv.ErrCredentialNotFound }
	return append([]byte(nil), s.data...), nil
}
func (s *mvTestCredentialStore) Delete() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) == 0 { return mv.ErrCredentialNotFound }
	s.data = nil
	return nil
}

type mvTestRoundTripper struct {
	target string
	next http.RoundTripper
}
func (r mvTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = "http"
	u.Host = strings.TrimPrefix(r.target, "http://")
	clone.URL = &u
	return r.next.RoundTrip(clone)
}

func newMVServiceTestServer(t *testing.T, handler http.HandlerFunc) (*MVService, *httptest.Server, *mvTestCredentialStore) {
	t.Helper()
	server := httptest.NewServer(handler)
	store := &mvTestCredentialStore{}
	transport := mvTestRoundTripper{target: server.URL, next: http.DefaultTransport}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	auth, err := mv.NewAuthManager(store, client)
	if err != nil { t.Fatal(err) }
	service, err := NewMVService(t.TempDir(), t.TempDir())
	if err != nil { t.Fatal(err) }
	service.auth = auth
	service.api = mv.NewAPIClient(client)
	service.setRunning(true)
	return service, server, store
}

func saveMVTestSession(t *testing.T, store *mvTestCredentialStore) {
	t.Helper()
	data, err := json.Marshal(mv.Credentials{Cookie: "MUSIC_U=test-session; __csrf=test-csrf"})
	if err != nil { t.Fatal(err) }
	if err := store.Save(data); err != nil { t.Fatal(err) }
}

func TestMVFavoritesRemainLocalAcrossRemoteLoginAndLogout(t *testing.T) {
	var accountCode = 200
	serverHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/weapi/nuser/account/get":
			if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=test-session") { t.Errorf("account request missing session cookie: %q", r.Header.Get("Cookie")) }
			if accountCode == 301 { _, _ = w.Write([]byte(`{"code":301,"msg":"需要登录"}`)); return }
			_, _ = w.Write([]byte(`{"code":200,"profile":{"userId":123,"nickname":"MV Tester"}}`))
		case "/weapi/cloudvideo/allvideo/sublist":
			if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=test-session") { t.Errorf("favorites request missing session cookie: %q", r.Header.Get("Cookie")) }
			_, _ = w.Write([]byte(`{"code":200,"data":{"list":[{"id":9001,"name":"Remote MV","artistName":"Remote Artist","cover":"https://example.com/remote.jpg","duration":90000}]}}`))
		default:
			http.NotFound(w, r)
		}
	})
	service, server, store := newMVServiceTestServer(t, serverHandler)
	defer server.Close()

	if _, err := service.AddLocalMVFavorite("1001", "Local MV", "Local Artist", "https://example.com/local.jpg", 60000); err != nil { t.Fatal(err) }
	local, err := service.ListMVFavorites(100, 0)
	if err != nil { t.Fatal(err) }
	if local.Source != "local" || len(local.Items) != 1 || local.Items[0].ID != "1001" { t.Fatalf("unexpected local snapshot: %#v", local) }

	saveMVTestSession(t, store)
	remote, err := service.ListMVFavorites(100, 0)
	if err != nil { t.Fatal(err) }
	if remote.Source != "netease" || !remote.LoggedIn || len(remote.Items) != 1 || remote.Items[0].ID != "9001" {
		t.Fatalf("unexpected remote snapshot: %#v", remote)
	}
	persistedLocal, err := service.ListLocalMVFavorites()
	if err != nil || len(persistedLocal) != 1 || persistedLocal[0].ID != "1001" {
		t.Fatalf("remote login changed local favorites: items=%#v err=%v", persistedLocal, err)
	}

	if err := service.LogoutNetEase(); err != nil { t.Fatal(err) }
	afterLogout, err := service.ListMVFavorites(100, 0)
	if err != nil { t.Fatal(err) }
	if afterLogout.Source != "local" || afterLogout.LoggedIn || len(afterLogout.Items) != 1 || afterLogout.Items[0].ID != "1001" {
		t.Fatalf("local favorites were not restored after logout: %#v", afterLogout)
	}
}

func TestMVExpiredRemoteSessionFallsBackToLocalWithoutLosingFavorites(t *testing.T) {
	var accountCode = 301
	service, server, store := newMVServiceTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/weapi/nuser/account/get" {
			_, _ = w.Write([]byte(`{"code":301,"msg":"需要登录"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	_ = accountCode
	if _, err := service.AddLocalMVFavorite("2002", "Kept Local MV", "", "", 0); err != nil { t.Fatal(err) }
	saveMVTestSession(t, store)
	snapshot, err := service.ListMVFavorites(100, 0)
	if err != nil { t.Fatal(err) }
	if snapshot.Source != "local" || snapshot.LoggedIn || len(snapshot.Items) != 1 || snapshot.Items[0].ID != "2002" {
		t.Fatalf("expired session did not fall back to local favorites: %#v", snapshot)
	}
	if _, err := store.Load(); err != mv.ErrCredentialNotFound {
		t.Fatalf("expired session credentials were not invalidated: %v", err)
	}
}

func TestMVRemoteFavoriteMutationUsesNetEaseOnlyWhenLoggedIn(t *testing.T) {
	var mutationPath string
	service, server, store := newMVServiceTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/weapi/nuser/account/get":
			_, _ = w.Write([]byte(`{"code":200,"profile":{"userId":123,"nickname":"MV Tester"}}`))
		case "/weapi/mv/sub":
			mutationPath = r.URL.Path
			if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=test-session") { t.Errorf("remote favorite request missing cookie") }
			_, _ = w.Write([]byte(`{"code":200,"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	saveMVTestSession(t, store)
	favorited, err := service.ToggleMVFavorite(mv.MVItem{ID:"3003", Title:"Remote mutation"}, true)
	if err != nil { t.Fatal(err) }
	if !favorited || mutationPath != "/weapi/mv/sub" { t.Fatalf("unexpected remote mutation result: favorited=%v path=%q", favorited, mutationPath) }
	local, err := service.ListLocalMVFavorites()
	if err != nil || len(local) != 0 { t.Fatalf("remote mutation wrote local favorites: %#v err=%v", local, err) }

	if err := service.LogoutNetEase(); err != nil { t.Fatal(err) }
	if _, err := service.ToggleMVFavorite(mv.MVItem{ID:"3003", Title:"Local mutation"}, true); err != nil { t.Fatal(err) }
	local, err = service.ListLocalMVFavorites()
	if err != nil || len(local) != 1 || local[0].ID != "3003" { t.Fatalf("local mutation did not persist locally: %#v err=%v", local, err) }
	_ = context.Background()
}
