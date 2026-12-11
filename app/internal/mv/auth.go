package mv

import (
	"context"
	"compress/zlib"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultInterfaceHost = "https://interface.music.163.com"
	qrLoginLifetime = 180 * time.Second
)

var ErrCredentialNotFound = errors.New("NetEase MV credentials not found")

type CredentialStore interface {
	Save([]byte) error
	Load() ([]byte, error)
	Delete() error
}

type Credentials struct {
	Cookie string `json:"cookie"`
	UserID string `json:"user_id,omitempty"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

type Account struct {
	UserID  string `json:"user_id"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar,omitempty"`
	IsLogin bool   `json:"is_login"`
}

type LoginSession struct {
	ID            string    `json:"id"`
	QRCodeURL     string    `json:"qr_code_url"`
	QRCodeDataURL string    `json:"qr_code_data_url"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type LoginStatus struct {
	Status  string   `json:"status"`
	Message string   `json:"message,omitempty"`
	Account *Account `json:"account,omitempty"`
}

type pendingLogin struct {
	key       string
	expiresAt time.Time
}

type AuthManager struct {
	store         CredentialStore
	httpClient    *http.Client
	apiClient     *APIClient
	interfaceHost string
	now           func() time.Time
	mu            sync.Mutex
	pending       map[string]pendingLogin
}

func NewAuthManager(store CredentialStore, client *http.Client) (*AuthManager, error) {
	if store == nil {
		return nil, errors.New("NetEase credential store is required")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	apiClient := NewAPIClient(client)
	return &AuthManager{
		store: store, httpClient: client, apiClient: apiClient,
		interfaceHost: defaultInterfaceHost, now: time.Now,
		pending: make(map[string]pendingLogin),
	}, nil
}

func (m *AuthManager) BeginLogin(ctx context.Context) (LoginSession, error) {
	if m == nil || m.httpClient == nil {
		return LoginSession{}, errors.New("NetEase authentication service is unavailable")
	}
	result, _, err := m.requestEAPI(ctx, "/api/login/qrcode/unikey", map[string]any{"type": 3}, "")
	if err != nil {
		return LoginSession{}, fmt.Errorf("generate NetEase login QR key: %w", err)
	}
	key := findString(result, "unikey", "key")
	if key == "" {
		return LoginSession{}, errors.New("网易云未返回二维码登录 key")
	}
	qrURL := "https://music.163.com/login?codekey=" + key
	png, err := qrcode.Encode(qrURL, qrcode.Medium, 280)
	if err != nil {
		return LoginSession{}, fmt.Errorf("encode NetEase login QR code: %w", err)
	}
	id, err := randomLoginID()
	if err != nil {
		return LoginSession{}, err
	}
	expires := m.now().Add(qrLoginLifetime)
	m.mu.Lock()
	for sessionID, session := range m.pending {
		if !m.now().Before(session.expiresAt) {
			delete(m.pending, sessionID)
		}
	}
	m.pending[id] = pendingLogin{key: key, expiresAt: expires}
	m.mu.Unlock()
	return LoginSession{
		ID: id, QRCodeURL: qrURL,
		QRCodeDataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		ExpiresAt: expires,
	}, nil
}

func (m *AuthManager) PollLogin(ctx context.Context, sessionID string) (LoginStatus, error) {
	if m == nil {
		return LoginStatus{}, errors.New("NetEase authentication service is unavailable")
	}
	m.mu.Lock()
	session, ok := m.pending[sessionID]
	if ok && !m.now().Before(session.expiresAt) {
		delete(m.pending, sessionID)
		ok = false
	}
	m.mu.Unlock()
	if !ok {
		return LoginStatus{Status: "expired", Message: "二维码已失效，请重新生成"}, nil
	}
	result, responseCookies, err := m.requestEAPI(ctx, "/api/login/qrcode/client/login", map[string]any{
		"key": session.key, "type": 3,
	}, "")
	if err != nil {
		return LoginStatus{}, fmt.Errorf("poll NetEase QR login: %w", err)
	}
	code := responseCode(result["code"])
	switch code {
	case 800:
		m.deletePending(sessionID)
		return LoginStatus{Status: "expired", Message: "二维码已失效，请重新生成"}, nil
	case 801:
		return LoginStatus{Status: "waiting", Message: "请使用网易云音乐手机客户端扫码"}, nil
	case 802:
		return LoginStatus{Status: "scanned", Message: "已扫码，请在手机上确认登录"}, nil
	case 803:
		cookie := cookieHeaderFromResponse(result, responseCookies)
		if cookieValue(cookie, "MUSIC_U") == "" {
			return LoginStatus{}, errors.New("网易云扫码成功，但未返回 MUSIC_U 登录凭据")
		}
		account, err := m.fetchAccount(ctx, cookie)
		if err != nil {
			return LoginStatus{}, fmt.Errorf("verify NetEase account after QR login: %w", err)
		}
		credentials := Credentials{Cookie: cookie, UserID: account.UserID, Name: account.Name, Avatar: account.Avatar}
		data, err := json.Marshal(credentials)
		if err != nil {
			return LoginStatus{}, err
		}
		if err := m.store.Save(data); err != nil {
			return LoginStatus{}, fmt.Errorf("securely save NetEase credentials: %w", err)
		}
		m.deletePending(sessionID)
		return LoginStatus{Status: "success", Message: "网易云音乐登录成功", Account: account}, nil
	default:
		message := findString(result, "message", "msg")
		if message == "" {
			message = "网易云登录状态暂不可用"
		}
		return LoginStatus{Status: "waiting", Message: safeAPIMessage(message)}, nil
	}
}

func (m *AuthManager) CurrentAccount(ctx context.Context) (*Account, error) {
	if m == nil || m.store == nil {
		return nil, errors.New("NetEase authentication service is unavailable")
	}
	data, err := m.store.Load()
	if errors.Is(err, ErrCredentialNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read secure NetEase credentials: %w", err)
	}
	var credentials Credentials
	if err := json.Unmarshal(data, &credentials); err != nil || strings.TrimSpace(credentials.Cookie) == "" {
		return nil, errors.New("网易云登录凭据无效，请重新登录")
	}
	account, err := m.fetchAccount(ctx, credentials.Cookie)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Code == 301 || apiErr.Code == 302 || apiErr.Code == -101) {
			_ = m.store.Delete()
			return nil, nil
		}
		return nil, fmt.Errorf("verify NetEase login status: %w", err)
	}
	return account, nil
}

func (m *AuthManager) SessionCookie(ctx context.Context) (string, error) {
	account, err := m.CurrentAccount(ctx)
	if err != nil {
		return "", err
	}
	if account == nil || !account.IsLogin {
		return "", nil
	}
	data, err := m.store.Load()
	if err != nil {
		return "", fmt.Errorf("read NetEase session: %w", err)
	}
	var credentials Credentials
	if err := json.Unmarshal(data, &credentials); err != nil {
		return "", fmt.Errorf("decode NetEase session: %w", err)
	}
	return credentials.Cookie, nil
}

func (m *AuthManager) Logout() error {
	if m == nil || m.store == nil {
		return errors.New("NetEase authentication service is unavailable")
	}
	m.mu.Lock()
	m.pending = make(map[string]pendingLogin)
	m.mu.Unlock()
	if err := m.store.Delete(); err != nil && !errors.Is(err, ErrCredentialNotFound) {
		return err
	}
	return nil
}

func (m *AuthManager) fetchAccount(ctx context.Context, cookie string) (*Account, error) {
	result, err := m.apiClient.requestWeAPI(ctx, m.apiClient.musicHost, "/weapi/nuser/account/get", map[string]string{}, cookie)
	if err != nil {
		return nil, err
	}
	profile := nestedMap(result, "profile")
	if profile == nil {
		profile = nestedMap(nestedMap(result, "account"), "profile")
	}
	if profile == nil {
		return nil, errors.New("网易云账号信息响应缺少 profile")
	}
	userID := findString(profile, "userId", "id")
	name := findString(profile, "nickname", "name")
	avatar := findString(profile, "avatarUrl", "avatar")
	if userID == "" || name == "" {
		return nil, errors.New("网易云账号信息缺少用户 ID 或昵称")
	}
	return &Account{UserID: userID, Name: name, Avatar: avatar, IsLogin: true}, nil
}

func (m *AuthManager) requestEAPI(ctx context.Context, apiPath string, payload map[string]any, cookie string) (map[string]any, []*http.Cookie, error) {
	if ctx == nil {
		return nil, nil, errors.New("NetEase login context is required")
	}
	encrypted, err := encryptEAPI(apiPath, payload)
	if err != nil {
		return nil, nil, err
	}
	form := url.Values{"params": []string{encrypted}}.Encode()
	endpointPath := strings.Replace(apiPath, "/api/", "/eapi/", 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.interfaceHost, "/")+endpointPath, strings.NewReader(form))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/132.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, apiResponseLimit+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > apiResponseLimit {
		return nil, nil, errors.New("NetEase login response exceeded size limit")
	}
	body, err = decompressNetEaseResponse(body)
	if err != nil {
		return nil, nil, err
	}
	var result map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, nil, fmt.Errorf("decode NetEase login response (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, resp.Cookies(), fmt.Errorf("NetEase login endpoint returned HTTP %d", resp.StatusCode)
	}
	return result, resp.Cookies(), nil
}

func cookieHeaderFromResponse(result map[string]any, cookies []*http.Cookie) string {
	allowed := map[string]bool{"MUSIC_U": true, "__csrf": true, "MUSIC_A": true, "NMTID": true, "MUSIC_R_T": true}
	values := make(map[string]string)
	for _, cookie := range cookies {
		if allowed[cookie.Name] && cookie.Value != "" {
			values[cookie.Name] = cookie.Value
		}
	}
	if raw := findString(result, "cookie"); raw != "" {
		for _, part := range strings.Split(raw, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok && allowed[name] && strings.TrimSpace(value) != "" {
				values[name] = strings.TrimSpace(value)
			}
		}
	}
	order := []string{"MUSIC_U", "__csrf", "MUSIC_A", "NMTID", "MUSIC_R_T"}
	parts := make([]string, 0, len(values))
	for _, name := range order {
		if value := values[name]; value != "" {
			parts = append(parts, name+"="+value)
		}
	}
	return strings.Join(parts, "; ")
}

func findString(value map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := scalarString(value[key]); text != "" {
			return text
		}
	}
	if data := nestedMap(value, "data"); data != nil {
		for _, key := range keys {
			if text := scalarString(data[key]); text != "" {
				return text
			}
		}
	}
	return ""
}

func scalarString(value any) string {
	switch item := value.(type) {
	case string:
		return strings.TrimSpace(item)
	case json.Number:
		return item.String()
	case float64:
		return strconv.FormatInt(int64(item), 10)
	case int:
		return strconv.Itoa(item)
	case int64:
		return strconv.FormatInt(item, 10)
	default:
		return ""
	}
}

func nestedMap(value map[string]any, key string) map[string]any {
	if value == nil {
		return nil
	}
	result, _ := value[key].(map[string]any)
	return result
}

func randomLoginID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate login session ID: %w", err)
	}
	return fmt.Sprintf("%x", raw[:]), nil
}

func (m *AuthManager) deletePending(id string) {
	m.mu.Lock()
	delete(m.pending, id)
	m.mu.Unlock()
}
