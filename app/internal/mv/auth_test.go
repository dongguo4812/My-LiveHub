package mv

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryCredentialStore struct {
	mu sync.Mutex
	data []byte
}

func (s *memoryCredentialStore) Save(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append([]byte(nil), data...)
	return nil
}
func (s *memoryCredentialStore) Load() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) == 0 { return nil, ErrCredentialNotFound }
	return append([]byte(nil), s.data...), nil
}
func (s *memoryCredentialStore) Delete() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) == 0 { return ErrCredentialNotFound }
	s.data = nil
	return nil
}

func TestEncryptEAPIProducesHexPayload(t *testing.T) {
	value, err := encryptEAPI("/api/login/qrcode/unikey", map[string]any{"type": 3})
	if err != nil { t.Fatal(err) }
	if value == "" || len(value)%32 != 0 { t.Fatalf("unexpected EAPI payload length: %d", len(value)) }
	for _, char := range value {
		if !strings.ContainsRune("0123456789ABCDEF", char) { t.Fatalf("unexpected non-hex character %q", char) }
	}
}

func TestQRLoginFlowPersistsOnlyVerifiedSession(t *testing.T) {
	store := &memoryCredentialStore{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/login/qrcode/unikey":
			_, _ = w.Write([]byte(`{"code":200,"unikey":"test-key"}`))
		case "/eapi/login/qrcode/client/login":
			_, _ = w.Write([]byte(`{"code":803,"cookie":"MUSIC_U=session-token; __csrf=csrf-token"}`))
		case "/weapi/nuser/account/get":
			_, _ = w.Write([]byte(`{"code":200,"profile":{"userId":12345,"nickname":"tester","avatarUrl":"https://example.com/avatar.png"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	manager, err := NewAuthManager(store, server.Client())
	if err != nil { t.Fatal(err) }
	manager.interfaceHost = server.URL
	manager.apiClient.musicHost = server.URL

	session, err := manager.BeginLogin(context.Background())
	if err != nil { t.Fatal(err) }
	if session.ID == "" || !strings.HasPrefix(session.QRCodeDataURL, "data:image/png;base64,") {
		t.Fatalf("invalid QR session: %#v", session)
	}
	status, err := manager.PollLogin(context.Background(), session.ID)
	if err != nil { t.Fatal(err) }
	if status.Status != "success" || status.Account == nil || status.Account.UserID != "12345" {
		t.Fatalf("unexpected login status: %#v", status)
	}
	data, err := store.Load()
	if err != nil { t.Fatal(err) }
	var credentials Credentials
	if err := json.Unmarshal(data, &credentials); err != nil { t.Fatal(err) }
	if !strings.Contains(credentials.Cookie, "MUSIC_U=session-token") {
		t.Fatalf("verified cookie was not persisted: %#v", credentials)
	}
	account, err := manager.CurrentAccount(context.Background())
	if err != nil || account == nil || !account.IsLogin {
		t.Fatalf("saved session did not restore: account=%#v err=%v", account, err)
	}
	if err := manager.Logout(); err != nil { t.Fatal(err) }
	if _, err := store.Load(); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("logout did not delete credentials: %v", err)
	}
}

func TestQRLoginWaitingAndExpiredStatuses(t *testing.T) {
	store := &memoryCredentialStore{}
	code := 801
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eapi/login/qrcode/unikey" {
			_, _ = w.Write([]byte(`{"code":200,"unikey":"test-key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":` + string(rune('0'+code/100)) + string(rune('0'+(code/10)%10)) + string(rune('0'+code%10)) + `}`))
	}))
	defer server.Close()
	manager, err := NewAuthManager(store, server.Client())
	if err != nil { t.Fatal(err) }
	manager.interfaceHost = server.URL
	session, err := manager.BeginLogin(context.Background())
	if err != nil { t.Fatal(err) }
	status, err := manager.PollLogin(context.Background(), session.ID)
	if err != nil || status.Status != "waiting" {
		t.Fatalf("expected waiting status, got %#v err=%v", status, err)
	}
	manager.mu.Lock()
	manager.pending[session.ID] = pendingLogin{key: "test-key", expiresAt: manager.now().Add(-time.Second)}
	manager.mu.Unlock()
	status, err = manager.PollLogin(context.Background(), session.ID)
	if err != nil || status.Status != "expired" {
		t.Fatalf("expected expired status, got %#v err=%v", status, err)
	}
}
