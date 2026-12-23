package kuaishou

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
)

type memoryCredentialStore struct{ data []byte }

func (s *memoryCredentialStore) Save(data []byte) error {
	s.data = append([]byte(nil), data...)
	return nil
}
func (s *memoryCredentialStore) Load() ([]byte, error) {
	if len(s.data) == 0 { return nil, ErrCredentialNotFound }
	return append([]byte(nil), s.data...), nil
}
func (s *memoryCredentialStore) Delete() error { s.data = nil; return nil }

type rewriteTransport struct{ target string }

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = "http"
	u.Host = strings.TrimPrefix(t.target, "http://")
	clone.URL = &u
	return http.DefaultTransport.RoundTrip(clone)
}

func TestQRCodeLoginCarriesCookiesAndStoresLiveProfile(t *testing.T) {
	qrPNG, err := qrcode.Encode("https://id.kuaishou.com/qr/test", qrcode.Medium, 180)
	if err != nil { t.Fatal(err) }
	imageData := base64.StdEncoding.EncodeToString(qrPNG)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/c/infra/ks/qr/start":
			startCookie := r.Header.Get("Cookie")
			for _, expected := range []string{"did=", "didv=", "kwpsecproductname=PCLive"} {
				if !strings.Contains(startCookie, expected) { t.Errorf("qr/start cookie missing %q: %q", expected, startCookie) }
			}
			http.SetCookie(w, &http.Cookie{Name:"kwfv1", Value:"webweapon-snapshot", Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1, "qrLoginToken":"qr-token", "qrLoginSignature":"qr-signature", "imageData":imageData})
		case "/rest/c/infra/ks/qr/scanResult":
			if !strings.Contains(r.Header.Get("Cookie"), "kwfv1=webweapon-snapshot") { t.Errorf("scanResult did not receive qr/start cookie: %q", r.Header.Get("Cookie")) }
			http.SetCookie(w, &http.Cookie{Name:"scan_cookie", Value:"scan-value", Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1, "user":map[string]any{"user_id":"user-123"}})
		case "/rest/c/infra/ks/qr/acceptResult":
			if !strings.Contains(r.Header.Get("Cookie"), "scan_cookie=scan-value") { t.Errorf("acceptResult did not receive scan cookie: %q", r.Header.Get("Cookie")) }
			http.SetCookie(w, &http.Cookie{Name:"accept_cookie", Value:"accept-value", Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1, "qrToken":"confirmed-qr-token"})
		case "/pass/kuaishou/login/qr/callback":
			if !strings.Contains(r.FormValue("qrToken"), "confirmed-qr-token") { t.Errorf("missing QR token") }
			for _, expected := range []string{"kwfv1=webweapon-snapshot", "scan_cookie=scan-value", "accept_cookie=accept-value"} {
				if !strings.Contains(r.Header.Get("Cookie"), expected) { t.Errorf("callback cookie missing %q: %q", expected, r.Header.Get("Cookie")) }
			}
			http.SetCookie(w, &http.Cookie{Name:"passToken", Value:"pass-secret", Path:"/"})
			http.SetCookie(w, &http.Cookie{Name:"did", Value:"device-id", Path:"/"})
			http.SetCookie(w, &http.Cookie{Name:"userId", Value:"user-123", Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1})
		case "/":
			http.SetCookie(w, &http.Cookie{Name:"clientid", Value:"client-id", Path:"/"})
			_, _ = w.Write([]byte("ok"))
		case "/live_api/baseuser/userinfo":
			if r.Method != http.MethodGet { t.Errorf("profile method = %s, want GET", r.Method) }
			if !strings.Contains(r.Header.Get("Cookie"), "userId=user-123") { t.Errorf("baseuser profile request missing login cookie: %q", r.Header.Get("Cookie")) }
			if got := r.Header.Get("Kww"); got != "webweapon-snapshot###ssrc" { t.Errorf("profile Kww = %q, want normalized snapshot", got) }
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result":1,
				"data":map[string]any{
					"profile":map[string]any{
						"user":map[string]any{
							"userId":"user-123",
							"userName":"测试快手账号",
							"headUrl":"https://static.example/avatar.jpg",
						},
					},
				},
			})
		case "/pass/kuaishou/login/passToken":
			if !strings.Contains(r.Header.Get("Cookie"), "passToken=pass-secret") { t.Errorf("passToken cookie missing: %q", r.Header.Get("Cookie")) }
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1, "authToken":"auth-secret"})
		case "/rest/infra/sts":
			if r.URL.Query().Get("authToken") != "auth-secret" { t.Errorf("authToken missing") }
			http.SetCookie(w, &http.Cookie{Name:"kuaishou.live.web_st", Value:"web-st-secret", Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := server.Client()
	client.Transport = rewriteTransport{target:server.URL}
	store := &memoryCredentialStore{}
	manager, err := NewAuthManager(store, client)
	if err != nil { t.Fatal(err) }

	session, err := manager.BeginLogin(context.Background())
	if err != nil { t.Fatal(err) }
	if !strings.HasPrefix(session.QRCodeDataURL, "data:image/png;base64,") { t.Fatalf("invalid QR image data URL: %q", session.QRCodeDataURL) }

	status, err := manager.PollLogin(context.Background(), session.ID)
	if err != nil || status.Status != "scanned" { t.Fatalf("scan poll: %#v, %v", status, err) }
	status, err = manager.PollLogin(context.Background(), session.ID)
	if err != nil || status.Status != "success" { t.Fatalf("accept poll: %#v, %v", status, err) }
	if status.Account == nil || status.Account.UID != "user-123" || status.Account.Name != "测试快手账号" || status.Account.Avatar != "https://static.example/avatar.jpg" || !status.Account.IsLogin {
		t.Fatalf("unexpected account: %#v", status.Account)
	}

	var credentials Credentials
	if err := json.Unmarshal(store.data, &credentials); err != nil { t.Fatal(err) }
	if credentials.Name != "测试快手账号" || credentials.Avatar != "https://static.example/avatar.jpg" { t.Fatalf("profile was not persisted: %#v", credentials) }
	if credentials.UID != "user-123" || !strings.Contains(credentials.Cookie, "kuaishou.live.web_st=web-st-secret") || !strings.Contains(credentials.Cookie, "passToken=pass-secret") {
		t.Fatalf("incomplete credentials stored: %#v", credentials)
	}
	account, err := manager.CurrentAccount(context.Background())
	if err != nil || account == nil || account.UID != "user-123" || account.Name != "测试快手账号" || account.Avatar != "https://static.example/avatar.jpg" {
		t.Fatalf("stored account read failed: %#v, %v", account, err)
	}
}

func TestExtractQRScanAccount(t *testing.T) {
	got := extractQRScanAccount(map[string]any{
		"user":map[string]any{
			"userId":float64(12345),
			"userName":"扫码昵称",
			"headurl":"https://static.example/scan-avatar.jpg",
		},
	})
	if got.UID != "12345" || got.Name != "扫码昵称" || got.Avatar != "https://static.example/scan-avatar.jpg" {
		t.Fatalf("unexpected QR scan account: %#v", got)
	}
}

func TestFindProfileRecursively(t *testing.T) {
	got := findProfile(map[string]any{
		"result":1,
		"data":map[string]any{
			"nested":map[string]any{
				"user":map[string]any{
					"user_id":"uid-9",
					"nickname":"嵌套昵称",
					"avatarUrl":"https://static.example/nested.jpg",
				},
			},
		},
	})
	if got.UID != "uid-9" || got.Name != "嵌套昵称" || got.Avatar != "https://static.example/nested.jpg" {
		t.Fatalf("unexpected nested profile: %#v", got)
	}
}

func TestExtractInitialState(t *testing.T) {
	html := "<html><script>window.__INITIAL_STATE__ = {\"profile\":{\"user\":{\"userId\":\"u-1\",\"userName\":\"页面昵称\",\"avatar\":\"https://static.example/page.jpg\"}}};</script></html>"
	state := extractInitialState(html)
	got := findProfile(state)
	if got.UID != "u-1" || got.Name != "页面昵称" || got.Avatar != "https://static.example/page.jpg" {
		t.Fatalf("unexpected initial-state profile: %#v", got)
	}
}

func TestExpiredQRCodeClearsPendingSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"result":707, "error_msg":"expired"})
	}))
	defer server.Close()
	client := server.Client()
	client.Transport = rewriteTransport{target:server.URL}
	manager, err := NewAuthManager(&memoryCredentialStore{}, client)
	if err != nil { t.Fatal(err) }
	manager.pending["expired"] = pendingLogin{token:"token", signature:"signature", expiresAt:manager.now().Add(60_000_000_000), cookies:map[string]string{}}
	status, err := manager.PollLogin(context.Background(), "expired")
	if err != nil || status.Status != "expired" { t.Fatalf("got %#v, %v", status, err) }
	if _, ok := manager.pending["expired"]; ok { t.Fatal("expired session was not removed") }
}

func TestLogoutDeletesCredentialsAndPendingSessions(t *testing.T) {
	store := &memoryCredentialStore{data:[]byte("{\"cookie\":\"secret\",\"uid\":\"1\"}")}
	manager, err := NewAuthManager(store, nil)
	if err != nil { t.Fatal(err) }
	manager.pending["active"] = pendingLogin{token:"x", signature:"y", cookies:map[string]string{}}
	if err := manager.Logout(); err != nil { t.Fatal(err) }
	if _, err := store.Load(); !errors.Is(err, ErrCredentialNotFound) { t.Fatalf("credentials still exist: %v", err) }
	if len(manager.pending) != 0 { t.Fatal("pending QR sessions were not cleared") }
}
