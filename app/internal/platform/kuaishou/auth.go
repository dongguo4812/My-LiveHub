package kuaishou

import (
	"bytes"
	"crypto/rand"
	"strconv"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	passportHost = "https://id.kuaishou.com"
	liveHost = "https://live.kuaishou.com"
	loginSID = "kuaishou.live.web"
	qrLifetime = 180 * time.Second
	shortTimeout = 15 * time.Second
	longPollTimeout = 75 * time.Second
)

var ErrCredentialNotFound = errors.New("Kuaishou credentials not found")

type Credentials struct {
	Cookie string `json:"cookie"`
	UID string `json:"uid"`
	Name string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

type Account struct {
	UID string `json:"uid"`
	Name string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	IsLogin bool `json:"is_login"`
}


type LoginSession struct {
	ID string `json:"id"`
	QRCodeDataURL string `json:"qr_code_data_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type LoginStatus struct {
	Status string `json:"status"`
	Message string `json:"message,omitempty"`
	Account *Account `json:"account,omitempty"`
}

type pendingLogin struct {
	token string
	signature string
	expiresAt time.Time
	scanned bool
	cookies map[string]string
	scanAccount Account
}

type AuthManager struct {
	store CredentialStore
	client *http.Client
	now func() time.Time
	mu sync.Mutex
	pending map[string]pendingLogin
}

func NewAuthManager(store CredentialStore, client *http.Client) (*AuthManager, error) {
	if store == nil { return nil, errors.New("Kuaishou credential store is required") }
	if client == nil { client = &http.Client{Timeout: longPollTimeout} }
	clientCopy := *client
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 { return errors.New("快手登录重定向次数过多") }
		host := strings.ToLower(req.URL.Hostname())
		if host != "id.kuaishou.com" && host != "live.kuaishou.com" && host != "www.kuaishou.com" { return errors.New("快手请求重定向到非官方域名，已拒绝") }
		return nil
	}
	return &AuthManager{store:store, client:&clientCopy, now:time.Now, pending:make(map[string]pendingLogin)}, nil
}

func (m *AuthManager) BeginLogin(ctx context.Context) (LoginSession, error) {
	did, err := randomSessionID()
	if err != nil { return LoginSession{}, err }
	cookies := map[string]string{
		"did": "web_" + did,
		"didv": strconv.FormatInt(m.now().UnixMilli(), 10),
		"kwpsecproductname": "PCLive",
	}
	form := url.Values{"sid": {loginSID}, "channelType": {"UNKNOWN"}, "encryptHeaders": {""}}
	var result map[string]any
	resp, err := m.doForm(ctx, passportHost+"/rest/c/infra/ks/qr/start", form, shortTimeout, cookieHeader(cookies, nil), &result)
	if err != nil { return LoginSession{}, fmt.Errorf("生成快手登录二维码失败：%w", err) }
	mergeCookies(cookies, resp.Cookies())
	if number(result["result"]) != 1 { return LoginSession{}, apiError(result, "快手二维码接口返回异常") }
	token, signature := stringValue(result["qrLoginToken"]), stringValue(result["qrLoginSignature"])
	imageData := stringValue(result["imageData"])
	if token == "" || signature == "" || imageData == "" { return LoginSession{}, errors.New("快手二维码响应缺少必要字段") }
	if !strings.HasPrefix(imageData, "data:image/") { imageData = "data:image/png;base64," + strings.TrimPrefix(imageData, "base64,") }
	var png []byte
	if comma := strings.IndexByte(imageData, ','); comma >= 0 {
		png, _ = base64.StdEncoding.DecodeString(imageData[comma+1:])
	}
	if len(png) == 0 {
		png, _ = qrcode.Encode(imageData, qrcode.Medium, 280)
	}
	if len(png) == 0 { return LoginSession{}, errors.New("无法解析快手登录二维码图像") }
	id, err := randomSessionID(); if err != nil { return LoginSession{}, err }
	expires := m.now().Add(qrLifetime)
	if raw := result["expireTime"]; raw != nil {
		if n := number(raw); n > 0 {
			exp := time.UnixMilli(int64(n))
			if n < 1e12 { exp = time.Unix(int64(n), 0) }
			if exp.After(m.now()) { expires = exp }
		}
	}
	m.mu.Lock()
	for key, value := range m.pending { if !m.now().Before(value.expiresAt) { delete(m.pending,key) } }
	m.pending[id] = pendingLogin{token:token, signature:signature, expiresAt:expires, cookies:cloneCookies(cookies)}
	m.mu.Unlock()
	return LoginSession{ID:id, QRCodeDataURL:"data:image/png;base64,"+base64.StdEncoding.EncodeToString(png), ExpiresAt:expires}, nil
}

// PollLogin performs one long-poll phase. The first call waits for scanning;
// after the phone confirms, the next call exchanges the resulting QR token.
func (m *AuthManager) PollLogin(ctx context.Context, sessionID string) (LoginStatus, error) {
	m.mu.Lock()
	session, ok := m.pending[sessionID]
	if ok && !m.now().Before(session.expiresAt) { delete(m.pending,sessionID); ok = false }
	m.mu.Unlock()
	if !ok { return LoginStatus{Status:"expired", Message:"二维码已过期，请重新生成"}, nil }

	path := "/rest/c/infra/ks/qr/scanResult"
	if session.scanned { path = "/rest/c/infra/ks/qr/acceptResult" }
	form := url.Values{"qrLoginToken":{session.token}, "qrLoginSignature":{session.signature}, "sid":{loginSID}, "channelType":{"UNKNOWN"}, "encryptHeaders":{""}}
	var result map[string]any
	resp, err := m.doForm(ctx, passportHost+path, form, longPollTimeout, cookieHeader(session.cookies, nil), &result)
	if err != nil { return LoginStatus{}, fmt.Errorf("查询快手扫码状态失败：%w", err) }
	mergeCookies(session.cookies, resp.Cookies())
	if !session.scanned {
		if scanned := extractQRScanAccount(result); scanned.UID != "" || scanned.Name != "" || scanned.Avatar != "" {
			session.scanAccount = scanned
		}
	}
	code := number(result["result"])
	if code == 707 {
		m.deletePending(sessionID)
		return LoginStatus{Status:"expired", Message:"二维码已过期，请重新生成"}, nil
	}
	if code != 1 {
		m.mu.Lock()
		m.pending[sessionID] = session
		m.mu.Unlock()
		if session.scanned {
			return LoginStatus{Status:"scanned", Message:"已扫码，请在快手 APP 上确认登录"}, nil
		}
		return LoginStatus{Status:"pending", Message:"等待使用快手 APP 扫描二维码"}, nil
	}
	if !session.scanned {
		m.mu.Lock()
		session.scanned = true
		m.pending[sessionID] = session
		m.mu.Unlock()
		return LoginStatus{Status:"scanned", Message:"已扫码，请在快手 APP 上确认登录"}, nil
	}
	qrToken := stringValue(result["qrToken"])
	if qrToken == "" { return LoginStatus{}, errors.New("快手确认接口未返回 qrToken") }
	cookie, uid, err := m.exchangeQRToken(ctx, qrToken, session.cookies)
	if err != nil { return LoginStatus{}, err }
	profile := session.scanAccount
	var profileErr error
	if profile.Name == "" || profile.Avatar == "" {
		fetched, fetchErr := m.fetchAccountProfile(ctx, cookie, uid)
		profileErr = fetchErr
		if profile.Name == "" { profile.Name = fetched.Name }
		if profile.Avatar == "" { profile.Avatar = fetched.Avatar }
	}
	profile.UID = uid
	if profile.Name != "" && profile.Avatar != "" { profileErr = nil }
	name := profile.Name
	if name == "" { name = "快手用户" }
	message := "快手账号登录成功"
	if profileErr != nil {
		message = "快手账号已登录，但资料获取失败：" + profileErr.Error()
	}
	account := &Account{UID:uid, Name:name, Avatar:profile.Avatar, IsLogin:true}
	encoded, err := json.Marshal(Credentials{Cookie:cookie, UID:uid, Name:profile.Name, Avatar:profile.Avatar})
	if err != nil { return LoginStatus{}, err }
	if err := m.store.Save(encoded); err != nil { return LoginStatus{}, fmt.Errorf("加密保存快手登录凭据失败：%w", err) }
	m.deletePending(sessionID)
	return LoginStatus{Status:"success", Message:message, Account:account}, nil
}

func (m *AuthManager) exchangeQRToken(ctx context.Context, qrToken string, initialCookies map[string]string) (string, string, error) {
	jar := cloneCookies(initialCookies)
	form := url.Values{"qrToken":{qrToken}, "sid":{loginSID}}
	var callback map[string]any
	resp, err := m.doForm(ctx, passportHost+"/pass/kuaishou/login/qr/callback", form, shortTimeout, cookieHeader(jar, nil), &callback)
	if err != nil { return "", "", fmt.Errorf("快手登录回调失败：%w", err) }
	mergeCookies(jar, resp.Cookies())
	if callback["result"] != nil && number(callback["result"]) != 1 {
		return "", "", apiError(callback, "快手扫码确认失败")
	}
	if jar["passToken"] == "" { if token := stringValue(callback["passToken"]); token != "" { jar["passToken"] = token } }
	if jar["passToken"] == "" { return "", "", errors.New("快手登录回调未返回 passToken") }

	homeReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, liveHost+"/", nil)
	setHeaders(homeReq)
	homeReq.Header.Set("Cookie", cookieHeader(jar, nil))
	homeResp, err := m.client.Do(homeReq)
	if err != nil { return "", "", fmt.Errorf("访问快手直播首页失败：%w", err) }
	_, _ = io.Copy(io.Discard, io.LimitReader(homeResp.Body, 1<<20)); _ = homeResp.Body.Close()
	if homeResp.StatusCode < 200 || homeResp.StatusCode >= 400 { return "", "", fmt.Errorf("访问快手直播首页失败：HTTP %d", homeResp.StatusCode) }
	mergeCookies(jar, homeResp.Cookies())

	var tokenResult map[string]any
	tokenForm := url.Values{"sid":{loginSID}}
	tokenResp, err := m.doForm(ctx, passportHost+"/pass/kuaishou/login/passToken", tokenForm, shortTimeout, cookieHeader(jar, []string{"did","passToken","userId","kpn"}), &tokenResult)
	if err != nil { return "", "", fmt.Errorf("快手登录态换取 authToken 失败：%w", err) }
	mergeCookies(jar, tokenResp.Cookies())
	if number(tokenResult["result"]) != 1 { return "", "", apiError(tokenResult, "快手登录态校验失败") }
	authToken := stringValue(tokenResult["authToken"])
	if authToken == "" { authToken = stringValue(tokenResult[loginSID+".at"]) }
	if authToken == "" {
		for key, value := range tokenResult { if strings.HasSuffix(key, ".at") && stringValue(value) != "" { authToken = stringValue(value); break } }
	}
	if authToken == "" { return "", "", errors.New("快手登录态未返回 authToken") }

	stsURL := stringValue(tokenResult["stsUrl"])
	if stsURL == "" { stsURL = liveHost+"/rest/infra/sts" }
	parsed, err := url.Parse(stsURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "live.kuaishou.com" || parsed.User != nil {
		return "", "", errors.New("快手 STS 接口地址不可信，已拒绝请求")
	}
	query := parsed.Query(); query.Set("authToken",authToken); query.Set("sid",loginSID); parsed.RawQuery=query.Encode()
	stsResp, err := m.doForm(ctx, parsed.String(), url.Values{}, shortTimeout, cookieHeader(jar, []string{"did","passToken","userId","kpn","clientid","client_key"}), nil)
	if err != nil { return "", "", fmt.Errorf("快手直播凭据 web_st 换取失败：%w", err) }
	mergeCookies(jar, stsResp.Cookies())
	if jar[loginSID+"_st"] == "" { return "", "", errors.New("快手 STS 接口未下发 web_st，登录态不完整") }
	if jar["userId"] == "" { return "", "", errors.New("快手登录态缺少 userId") }
	return cookieHeader(jar,nil), jar["userId"], nil
}

func (m *AuthManager) doForm(ctx context.Context, endpoint string, form url.Values, timeout time.Duration, cookie string, target any) (*http.Response,error) {
	req, err := http.NewRequestWithContext(ctx,http.MethodPost,endpoint,strings.NewReader(form.Encode()))
	if err != nil { return nil,err }
	setHeaders(req); req.Header.Set("Content-Type","application/x-www-form-urlencoded")
	if cookie != "" { req.Header.Set("Cookie",cookie) }
	client := *m.client
	client.Timeout = timeout
	resp, err := client.Do(req)
	if err != nil { return nil,err }
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { _ = resp.Body.Close(); return nil,fmt.Errorf("HTTP %d",resp.StatusCode) }
	if target != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body,2<<20)).Decode(target); err != nil { _ = resp.Body.Close(); return nil,err }
	} else { _, _ = io.Copy(io.Discard,io.LimitReader(resp.Body,1<<20)) }
	_ = resp.Body.Close()
	return resp,nil
}

func (m *AuthManager) postForm(ctx context.Context, endpoint string, form url.Values, timeout time.Duration, cookie string, target any) error {
	resp,err:=m.doForm(ctx,endpoint,form,timeout,cookie,target)
	if err!=nil{return err}
	_ = resp.Body.Close()
	return nil
}


const kuaishouProfileURL = "https://live.kuaishou.com/live_api/baseuser/userinfo"

func (m *AuthManager) fetchAccountProfile(ctx context.Context, cookie, uid string) (Account, error) {
	account := Account{UID: uid}
	var lastErr error
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kuaishouProfileURL, nil)
	if err != nil { return account, err }
	setHeaders(req)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Origin", liveHost)
	req.Header.Set("Referer", liveHost+"/")
	if cookie != "" { req.Header.Set("Cookie", cookie) }
	if raw := firstNonEmpty(cookieValue(cookie, "kww"), cookieValue(cookie, "kwfv1")); raw != "" {
		kww := strings.TrimSpace(raw)
		if !strings.Contains(kww, "###ssr") { kww += "###ssrc" }
		req.Header.Set("Kww", kww)
	}
	client := *m.client
	client.Timeout = 10 * time.Second
	resp, err := client.Do(req)
	if err == nil {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var payload any
			decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload)
			_ = resp.Body.Close()
			if decodeErr == nil {
				if found := findProfile(payload); found.Name != "" {
					if found.UID == "" { found.UID = uid }
					return found, nil
				}
				lastErr = errors.New("快手 baseuser/userinfo 响应中未找到完整用户资料")
			} else { lastErr = fmt.Errorf("解析快手 baseuser/userinfo 响应失败：%w", decodeErr) }
		} else {
			lastErr = fmt.Errorf("快手 baseuser/userinfo 接口返回 HTTP %d", resp.StatusCode)
			_ = resp.Body.Close()
		}
	} else { lastErr = fmt.Errorf("请求快手 baseuser/userinfo 接口失败：%w", err) }

	// LIVE fallback: inspect __INITIAL_STATE__ on the authenticated live homepage
	// and the current user's profile page when the API does not expose a profile.
	candidates := []string{liveHost+"/", "https://www.kuaishou.com/"}
	if uid != "" {
		candidates = append(candidates, liveHost+"/u/"+url.PathEscape(uid))
		candidates = append(candidates, "https://www.kuaishou.com/u/"+url.PathEscape(uid))
		candidates = append(candidates, "https://www.kuaishou.com/profile/"+url.PathEscape(uid))
	}
	for _, target := range candidates {
		pageReq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if reqErr != nil { continue }
		setHeaders(pageReq)
		if cookie != "" { pageReq.Header.Set("Cookie", cookie) }
		pageClient := *m.client
		pageClient.Timeout = 10 * time.Second
		pageResp, pageErr := pageClient.Do(pageReq)
		if pageErr != nil { continue }
		if pageResp.StatusCode < 200 || pageResp.StatusCode >= 300 { _ = pageResp.Body.Close(); continue }
		body, readErr := io.ReadAll(io.LimitReader(pageResp.Body, 4<<20))
		_ = pageResp.Body.Close()
		if readErr != nil { continue }
		if state := extractInitialState(string(body)); state != nil {
			if found := findProfile(state); found.Name != "" {
				if found.UID == "" { found.UID = uid }
				return found, nil
			}
		}
	}
	if lastErr == nil { lastErr = errors.New("快手页面中未找到 __INITIAL_STATE__ 用户资料") }
	return account, lastErr
}

func extractQRScanAccount(payload map[string]any) Account {
	user, _ := payload["user"].(map[string]any)
	return Account{
		UID: firstString(user, "user_id", "userId", "uid"),
		Name: firstString(user, "user_name", "userName", "name"),
		Avatar: firstString(user, "headurl", "headUrl", "avatar", "avatarUrl"),
	}
}

func findProfile(value any) Account {
	switch v := value.(type) {
	case map[string]any:
		account := Account{
			UID: firstString(v, "user_id", "userId", "userIdStr", "uid", "id"),
			Name: firstString(v, "user_name", "userName", "nickname", "nickName", "name"),
			Avatar: firstString(v, "headurl", "headUrl", "avatar", "avatarUrl", "portrait", "profilePic"),
		}
		if account.UID != "" && account.Name != "" && account.UID != "1" {
			return account
		}
		for _, child := range v {
			if found := findProfile(child); found.Name != "" { return found }
		}
	case []any:
		for _, child := range v {
			if found := findProfile(child); found.Name != "" { return found }
		}
	case string:
		var decoded any
		if json.Unmarshal([]byte(v), &decoded) == nil { return findProfile(decoded) }
	}
	return Account{}
}

func extractInitialState(html string) any {
	const marker = "__INITIAL_STATE__"
	index := strings.Index(html, marker)
	if index < 0 { return nil }
	start := strings.IndexByte(html[index+len(marker):], '{')
	if start < 0 { return nil }
	start += index + len(marker)
	depth, inString, escaped := 0, false, false
	for i := start; i < len(html); i++ {
		ch := html[i]
		if inString {
			if escaped { escaped = false; continue }
			if ch == '\\' { escaped = true; continue }
			if ch == '"' { inString = false }
			continue
		}
		switch ch {
		case '"': inString = true
		case '{': depth++
		case '}':
			depth--
			if depth == 0 {
				var value any
				if json.Unmarshal([]byte(html[start:i+1]), &value) == nil { return value }
				return nil
			}
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values { if strings.TrimSpace(value) != "" { return strings.TrimSpace(value) } }
	return ""
}

func (m *AuthManager) LoadCredentials() (Credentials,error) {
	data,err:=m.store.Load()
	if err!=nil{return Credentials{},err}
	var credentials Credentials
	if err:=json.Unmarshal(data,&credentials);err!=nil{return Credentials{},fmt.Errorf("解析快手登录凭据失败：%w",err)}
	if credentials.Cookie=="" || credentials.UID=="" { return Credentials{},errors.New("快手登录凭据不完整，请重新登录") }
	return credentials,nil
}

func (m *AuthManager) CurrentAccount(ctx context.Context) (*Account,error) {
	credentials,err:=m.LoadCredentials()
	if errors.Is(err,ErrCredentialNotFound){return nil,nil}
	if err!=nil{return nil,fmt.Errorf("读取快手加密登录凭据失败：%w",err)}
	if credentials.Name=="" || credentials.Avatar=="" {
		profile,profileErr:=m.fetchAccountProfile(ctx,credentials.Cookie,credentials.UID)
		if profileErr != nil {
			return &Account{UID:credentials.UID,Name:credentials.Name,Avatar:credentials.Avatar,IsLogin:true}, fmt.Errorf("快手账号已登录，但资料刷新失败：%w", profileErr)
		}
		changed:=false
		if credentials.Name=="" && profile.Name!="" { credentials.Name=profile.Name;changed=true }
		if credentials.Avatar=="" && profile.Avatar!="" { credentials.Avatar=profile.Avatar;changed=true }
		if changed {
			if data,marshalErr:=json.Marshal(credentials);marshalErr==nil { _=m.store.Save(data) }
		}
	}
	name:=credentials.Name
	if name=="" { name="快手用户" }
	return &Account{UID:credentials.UID,Name:name,Avatar:credentials.Avatar,IsLogin:true},nil
}

func (m *AuthManager) Logout() error {
	m.mu.Lock();m.pending=make(map[string]pendingLogin);m.mu.Unlock()
	if err:=m.store.Delete();err!=nil&&!errors.Is(err,ErrCredentialNotFound){return err}
	return nil
}

func (m *AuthManager) deletePending(id string){m.mu.Lock();delete(m.pending,id);m.mu.Unlock()}

func setHeaders(req *http.Request){
	req.Header.Set("User-Agent","Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36")
	req.Header.Set("Referer",liveHost+"/")
	req.Header.Set("Accept","application/json, text/plain, */*")
}

func mergeCookies(jar map[string]string,cookies []*http.Cookie){
	for _,cookie:=range cookies { if cookie.Name!=""&&cookie.Value!="" { jar[cookie.Name]=cookie.Value } }
}

func cookieHeader(jar map[string]string, names []string) string {
	order:=names
	if order==nil { order=make([]string,0,len(jar)); for key:=range jar { order=append(order,key) } }
	var parts []string
	for _,name:=range order { if value:=jar[name];value!="" { parts=append(parts,name+"="+value) } }
	if names==nil { // deterministic order for persisted credentials
		// sort cookie names without introducing an additional dependency
		for i:=0;i<len(parts);i++ { for j:=i+1;j<len(parts);j++ { if bytes.Compare([]byte(parts[i]),[]byte(parts[j]))>0 { parts[i],parts[j]=parts[j],parts[i] } } }
	}
	return strings.Join(parts,"; ")
}

func apiError(data map[string]any,fallback string) error {
	if message:=stringValue(data["error_msg"]);message!="" { if len(message)>180 {message=message[:180]}; return errors.New(message) }
	return errors.New(fallback)
}

func stringValue(value any) string { if value==nil{return ""}; return strings.TrimSpace(fmt.Sprint(value)) }
func firstString(values map[string]any, keys ...string) string { for _, key := range keys { if values != nil { if value := stringValue(values[key]); value != "" { return value } } }; return "" }

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(key, name) { return strings.TrimSpace(value) }
	}
	return ""
}

func cloneCookies(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source { result[key] = value }
	return result
}
func number(value any) float64 { switch v:=value.(type){case float64:return v;case json.Number:n,_:=v.Float64();return n;case int:return float64(v);case string:n,_:=strconv.ParseFloat(v,64);return n}; return 0 }

func randomSessionID()(string,error){var b [16]byte;if _,err:=io.ReadFull(rand.Reader,b[:]);err!=nil{return "",err};return fmt.Sprintf("%x",b[:]),nil}
