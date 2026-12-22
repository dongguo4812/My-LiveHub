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
	form := url.Values{"sid": {loginSID}}
	var result map[string]any
	if err := m.postForm(ctx, passportHost+"/rest/c/infra/ks/qr/start", form, shortTimeout, "", &result); err != nil { return LoginSession{}, fmt.Errorf("生成快手登录二维码失败：%w", err) }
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
	m.pending[id] = pendingLogin{token:token, signature:signature, expiresAt:expires}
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
	form := url.Values{"qrLoginToken":{session.token}, "qrLoginSignature":{session.signature}, "sid":{loginSID}}
	var result map[string]any
	if err := m.postForm(ctx, passportHost+path, form, longPollTimeout, "", &result); err != nil { return LoginStatus{}, fmt.Errorf("查询快手扫码状态失败：%w", err) }
	code := number(result["result"])
	if code == 707 {
		m.deletePending(sessionID)
		return LoginStatus{Status:"expired", Message:"二维码已过期，请重新生成"}, nil
	}
	if code != 1 { return LoginStatus{}, apiError(result, "快手扫码状态异常") }
	if !session.scanned {
		m.mu.Lock()
		session.scanned = true
		m.pending[sessionID] = session
		m.mu.Unlock()
		return LoginStatus{Status:"scanned", Message:"已扫码，请在快手 APP 上确认登录"}, nil
	}
	qrToken := stringValue(result["qrToken"])
	if qrToken == "" { return LoginStatus{}, errors.New("快手确认接口未返回 qrToken") }
	cookie, uid, err := m.exchangeQRToken(ctx, qrToken)
	if err != nil { return LoginStatus{}, err }
	profile, profileErr := m.fetchAccountProfile(ctx, cookie, uid)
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

func (m *AuthManager) exchangeQRToken(ctx context.Context, qrToken string) (string, string, error) {
	jar := make(map[string]string)
	form := url.Values{"qrToken":{qrToken}, "sid":{loginSID}}
	var callback map[string]any
	resp, err := m.doForm(ctx, passportHost+"/pass/kuaishou/login/qr/callback", form, shortTimeout, "", &callback)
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


const (
	kuaishouGraphQLURL = "https://www.kuaishou.com/graphql"
	kuaishouProfileReferer = "https://www.kuaishou.com/myFollow"
	kuaishouUserInfoQuery = "query userInfoQuery { userInfo { id name avatar eid userId __typename } }"
	kuaishouVisionProfileReducedQuery = "query visionProfileReduced($userId: String) { visionProfileReduced(userId: $userId) { result hostName userProfile { profile { gender user_name user_id headurl user_text user_profile_bg_url __typename } isFollowing isUserIsolated livingInfo __typename } __typename } }"
)

func (m *AuthManager) fetchAccountProfile(ctx context.Context, cookie, uid string) (Account, error) {
	account := Account{UID: uid}

	// Follow Catbus' verified web-client flow: userInfoQuery resolves the
	// currently authenticated account from its Cookie session. It does not
	// require a creator ID and must not be confused with /userinfo/byid.
	userInfo, err := m.kuaishouGraphQL(ctx, cookie, "userInfoQuery", kuaishouUserInfoQuery)
	if err == nil {
		account.Name = firstString(userInfo, "name")
		account.Avatar = firstString(userInfo, "avatar")
		if account.Name != "" && account.Avatar != "" {
			return account, nil
		}
	}

	// The web client's visionProfileReduced query also resolves the current
	// account when userId is omitted. Use it to fill any missing profile field.
	reduced, reducedErr := m.kuaishouGraphQL(ctx, cookie, "visionProfileReduced", kuaishouVisionProfileReducedQuery)
	if reducedErr == nil {
		userProfile, _ := reduced["userProfile"].(map[string]any)
		profile, _ := userProfile["profile"].(map[string]any)
		if account.Name == "" {
			account.Name = firstString(profile, "user_name")
		}
		if account.Avatar == "" {
			account.Avatar = firstString(profile, "headurl")
		}
	}

	if account.Name == "" && account.Avatar == "" {
		return account, fmt.Errorf("userInfoQuery 与 visionProfileReduced 均未返回昵称和头像（userInfoQuery: %v；visionProfileReduced: %v）", err, reducedErr)
	}
	if account.Name == "" || account.Avatar == "" {
		return account, fmt.Errorf("快手资料不完整（昵称=%t，头像=%t；userInfoQuery: %v；visionProfileReduced: %v）", account.Name != "", account.Avatar != "", err, reducedErr)
	}
	return account, nil
}

func (m *AuthManager) kuaishouGraphQL(ctx context.Context, cookie, operation, query string) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{
		"operationName": operation,
		"variables":     map[string]any{},
		"query":         query,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, kuaishouGraphQLURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://www.kuaishou.com")
	req.Header.Set("Referer", kuaishouProfileReferer)
	// Catbus' Ks.s.kww() returns the page's kwfv1 snapshot unchanged.
	// Do not use the WebSocket-specific ###ssrc/###ssrd suffixes here.
	profileKww := cookieValue(cookie, "kwfv1")
	if profileKww == "" {
		return nil, errors.New("登录 Cookie 缺少 kwfv1；尚未完成 Catbus WebWeapon 会话初始化")
	}
	req.Header.Set("Kww", profileKww)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	client := *m.client
	client.Timeout = 10 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("快手用户资料 GraphQL 接口返回 HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Data   map[string]any `json:"data"`
		Errors []any          `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("解析快手用户资料响应失败：%w", err)
	}
	if len(payload.Errors) > 0 {
		return nil, errors.New("快手用户资料 GraphQL 查询失败")
	}

	if operation == "userInfoQuery" {
		userInfo, _ := payload.Data["userInfo"].(map[string]any)
		if userInfo == nil {
			return nil, errors.New("快手用户资料响应缺少 userInfo")
		}
		return userInfo, nil
	}
	reduced, _ := payload.Data["visionProfileReduced"].(map[string]any)
	if reduced == nil {
		return nil, errors.New("快手用户资料响应缺少 visionProfileReduced")
	}
	return reduced, nil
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
func firstString(values map[string]any, key string) string { if values == nil { return "" }; return stringValue(values[key]) }

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && key == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
func number(value any) float64 { switch v:=value.(type){case float64:return v;case json.Number:n,_:=v.Float64();return n;case int:return float64(v);case string:n,_:=strconv.ParseFloat(v,64);return n}; return 0 }

func randomSessionID()(string,error){var b [16]byte;if _,err:=io.ReadFull(rand.Reader,b[:]);err!=nil{return "",err};return fmt.Sprintf("%x",b[:]),nil}
