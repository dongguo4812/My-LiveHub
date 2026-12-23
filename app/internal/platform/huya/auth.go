package huya

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	udbBaseURL = "https://udblgn.huya.com"
	udbAppID = "5002"
	udbHomePage = "https%3A%2F%2Fwww.huya.com%2F"
	huyaUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36"
	huyaQRLifetime = 3 * time.Minute
	huyaRequestLimit = 2 << 20
)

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

type udbReply struct {
	ReturnCode json.Number `json:"returnCode"`
	Message string `json:"message"`
	Description string `json:"description"`
	Data json.RawMessage `json:"data"`
}

func (r udbReply) apiError() error {
	message := r.Description
	if message == "" { message = r.Message }
	return fmt.Errorf("虎牙登录接口返回 %s：%s", r.ReturnCode.String(), safeHuyaMessage(message))
}

type pendingHuyaLogin struct {
	qrID string
	expiresAt time.Time
	client *http.Client
	jar http.CookieJar
	guid string
}

type AuthManager struct {
	store CredentialStore
	client *http.Client
	now func() time.Time
	mu sync.Mutex
	pending map[string]*pendingHuyaLogin
}

func NewAuthManager(store CredentialStore, client *http.Client) (*AuthManager, error) {
	if store == nil { return nil, errors.New("Huya credential store is required") }
	if client == nil { client = &http.Client{Timeout: 15 * time.Second} }
	copyClient := *client
	copyClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 { return errors.New("虎牙登录重定向次数过多") }
		if !trustedHuyaHost(req.URL.Hostname()) { return fmt.Errorf("虎牙登录重定向到非官方域名：%s", req.URL.Hostname()) }
		return nil
	}
	return &AuthManager{store:store, client:&copyClient, now:time.Now, pending:make(map[string]*pendingHuyaLogin)}, nil
}

func (m *AuthManager) BeginLogin(ctx context.Context) (LoginSession, error) {
	guid := randomHuyaID()
	jar, err := cookiejar.New(nil); if err != nil { return LoginSession{}, err }
	client := *m.client
	client.Jar = jar
	session := &pendingHuyaLogin{expiresAt:m.now().Add(huyaQRLifetime), client:&client, jar:jar, guid:guid}
	body := map[string]any{
		"uri":"70001", "version":"2.6", "context":"WB-"+guid+"--", "appId":udbAppID,
		"sdid":"", "lcid":"2052", "byPass":"3", "requestId":fmt.Sprintf("%d",m.now().UnixNano()%1e9),
		"authId":"", "data":map[string]string{"behavior":"","page":udbHomePage},
	}
	reply, err := m.callUDB(ctx, session, "/qrLgn/getQrId", body)
	if err != nil { return LoginSession{}, fmt.Errorf("生成虎牙登录二维码失败：%w",err) }
	if reply.ReturnCode.String() != "0" { return LoginSession{}, reply.apiError() }
	var data struct { QRID string `json:"qrId"` }
	if err := json.Unmarshal(reply.Data,&data); err != nil || data.QRID == "" { return LoginSession{}, errors.New("虎牙二维码响应缺少 qrId") }
	session.qrID=data.QRID
	qrURL:=udbBaseURL+"/qrLgn/getQrImg?k="+url.QueryEscape(data.QRID)+"&appId="+udbAppID
	png,err:=m.doHuya(ctx,session,http.MethodGet,qrURL,nil)
	if err!=nil{return LoginSession{},fmt.Errorf("获取虎牙二维码图片失败：%w",err)}
	if !bytes.HasPrefix(png,[]byte("\x89PNG\r\n\x1a\n")) { return LoginSession{},errors.New("虎牙二维码图片格式异常") }
	id:=randomHuyaID()
	m.mu.Lock()
	for key,value:=range m.pending { if !m.now().Before(value.expiresAt){delete(m.pending,key)} }
	m.pending[id]=session
	m.mu.Unlock()
	return LoginSession{ID:id,QRCodeDataURL:"data:image/png;base64,"+base64.StdEncoding.EncodeToString(png),ExpiresAt:session.expiresAt},nil
}

// PollLogin checks one UDB scan state. The browser session cookie jar is kept
// between requests; the authenticated domain cookies are persisted only after
// Huya reports stage=2 (phone confirmation completed).
func (m *AuthManager) PollLogin(ctx context.Context, id string) (LoginStatus,error) {
	m.mu.Lock(); session:=m.pending[id]
	if session!=nil && !m.now().Before(session.expiresAt){delete(m.pending,id);session=nil}
	m.mu.Unlock()
	if session==nil{return LoginStatus{Status:"expired",Message:"二维码已过期，请重新生成"},nil}
	body:=map[string]any{
		"uri":"70003","version":"2.6","context":"WB-"+session.guid+"--","appId":udbAppID,
		"sdid":"","lcid":"2052","byPass":"3","requestId":fmt.Sprintf("%d",m.now().UnixNano()%1e9),
		"authId":"","data":map[string]string{"qrId":session.qrID,"remember":"1","behavior":"","page":udbHomePage},
	}
	reply,err:=m.callUDB(ctx,session,"/qrLgn/tryQrLogin",body)
	if err!=nil{return LoginStatus{},fmt.Errorf("查询虎牙扫码状态失败：%w",err)}
	if reply.ReturnCode.String()!="0"{
		m.deletePending(id)
		return LoginStatus{Status:"expired",Message:"虎牙二维码已失效，请重新生成"},nil
	}
	var data struct {
		Stage int `json:"stage"`
		DomainURLList json.RawMessage `json:"domainUrlList"`
	}
	if err:=json.Unmarshal(reply.Data,&data);err!=nil{return LoginStatus{},fmt.Errorf("解析虎牙扫码状态失败：%w",err)}
	if data.Stage==0{return LoginStatus{Status:"pending",Message:"等待使用虎牙 APP 扫描二维码"},nil}
	if data.Stage==1{return LoginStatus{Status:"scanned",Message:"已扫码，请在虎牙 APP 上确认登录"},nil}
	if data.Stage!=2{return LoginStatus{},fmt.Errorf("虎牙返回未知扫码阶段：%d",data.Stage)}
	domainURLs:=parseHuyaDomainURLs(data.DomainURLList)
	for _,target:=range domainURLs{
		parsed,parseErr:=url.Parse(target)
		if parseErr!=nil || parsed.Scheme!="https" || !trustedHuyaHost(parsed.Hostname()) { continue }
		_,_ = m.doHuya(ctx,session,http.MethodGet,target,nil)
	}
	cookies:=session.jar.Cookies(mustURL("https://www.huya.com/"))
	for _,target:=range domainURLs{if parsed,parseErr:=url.Parse(target);parseErr==nil&&parsed.Scheme=="https"&&trustedHuyaHost(parsed.Hostname()){cookies=append(cookies,session.jar.Cookies(parsed)...)} }
	uid,name,avatar:=extractHuyaIdentity(cookies)
	if uid=="" {
		// UDB may issue yyuid on the auth domain rather than www.huya.com.
		cookies=append(cookies,session.jar.Cookies(mustURL(udbBaseURL))...)
		uid,name,avatar=extractHuyaIdentity(cookies)
	}
	if uid=="" { return LoginStatus{},errors.New("虎牙扫码已确认，但登录 Cookie 中没有 yyuid，无法确认账号身份") }
	cookieHeader:=formatHuyaCookies(cookies)
	if cookieHeader==""{return LoginStatus{},errors.New("虎牙扫码已确认，但没有获取到可用登录 Cookie")}
	// The login cookies usually identify the account but do not contain its
	// public profile. Resolve nickname/avatar from Huya's mobile user page;
	// keep cookie-derived values as a fallback so profile lookup cannot break login.
	profileCtx,profileCancel:=context.WithTimeout(ctx,5*time.Second)
	profileName,profileAvatar,profileErr:=m.fetchHuyaUserProfile(profileCtx,session.client,uid,cookieHeader)
	profileCancel()
	if profileErr==nil{
		if profileName!=""{name=profileName}
		if profileAvatar!=""{avatar=profileAvatar}
	}
	account:=Account{UID:uid,Name:name,Avatar:avatar,IsLogin:true}
	if account.Name==""{account.Name="虎牙用户"}
	encoded,err:=json.Marshal(Credentials{Cookie:cookieHeader,UID:uid,Name:account.Name,Avatar:avatar})
	if err!=nil{return LoginStatus{},err}
	if err:=m.store.Save(encoded);err!=nil{return LoginStatus{},fmt.Errorf("加密保存虎牙登录凭据失败：%w",err)}
	m.deletePending(id)
	return LoginStatus{Status:"success",Message:"虎牙账号登录成功",Account:&account},nil
}

func (m *AuthManager) CurrentAccount(ctx context.Context)(*Account,error){
	credentials,err:=m.LoadCredentials()
	if errors.Is(err,ErrCredentialNotFound){return nil,nil}
	if err!=nil{return nil,err}
	if strings.TrimSpace(credentials.Avatar)=="" || strings.TrimSpace(credentials.Name)=="" || credentials.Name=="虎牙用户" {
		profileCtx,cancel:=context.WithTimeout(ctx,5*time.Second)
		name,avatar,profileErr:=m.fetchHuyaUserProfile(profileCtx,m.client,credentials.UID,credentials.Cookie)
		cancel()
		if profileErr==nil{
			if name!=""{credentials.Name=name}
			if avatar!=""{credentials.Avatar=avatar}
			if updated,marshalErr:=json.Marshal(credentials);marshalErr==nil{_ = m.store.Save(updated)}
		}
	}
	return &Account{UID:credentials.UID,Name:firstHuyaString(credentials.Name,"虎牙用户"),Avatar:credentials.Avatar,IsLogin:true},nil
}

func (m *AuthManager) LoadCredentials()(Credentials,error){
	raw,err:=m.store.Load()
	if err!=nil{return Credentials{},err}
	var credentials Credentials
	if err:=json.Unmarshal(raw,&credentials);err!=nil{return Credentials{},fmt.Errorf("解析虎牙登录凭据失败：%w",err)}
	if strings.TrimSpace(credentials.Cookie)=="" || strings.TrimSpace(credentials.UID)=="" {return Credentials{},errors.New("虎牙登录凭据不完整，请重新扫码登录")}
	return credentials,nil
}

func (m *AuthManager) Logout()error{
	m.mu.Lock();m.pending=make(map[string]*pendingHuyaLogin);m.mu.Unlock()
	if err:=m.store.Delete();err!=nil&&!errors.Is(err,ErrCredentialNotFound){return err}
	return nil
}

func (m *AuthManager) callUDB(ctx context.Context,s *pendingHuyaLogin,path string,body any)(udbReply,error){
	raw,err:=json.Marshal(body);if err!=nil{return udbReply{},err}
	response,err:=m.doHuya(ctx,s,http.MethodPost,udbBaseURL+path,raw)
	if err!=nil{return udbReply{},err}
	var reply udbReply
	decoder:=json.NewDecoder(bytes.NewReader(response));decoder.UseNumber()
	if err:=decoder.Decode(&reply);err!=nil{return udbReply{},fmt.Errorf("虎牙 UDB 响应不是有效 JSON：%w",err)}
	return reply,nil
}

func (m *AuthManager) doHuya(ctx context.Context,s *pendingHuyaLogin,method,endpoint string,body []byte)([]byte,error){
	req,err:=http.NewRequestWithContext(ctx,method,endpoint,bytes.NewReader(body));if err!=nil{return nil,err}
	req.Header.Set("User-Agent",huyaUserAgent);req.Header.Set("Referer","https://www.huya.com/")
	req.Header.Set("Accept","application/json, text/plain, */*")
	if method==http.MethodPost{req.Header.Set("Content-Type","application/json;charset=UTF-8")}
	resp,err:=s.client.Do(req);if err!=nil{return nil,err};defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return nil,fmt.Errorf("HTTP %d",resp.StatusCode)}
	return io.ReadAll(io.LimitReader(resp.Body,huyaRequestLimit))
}

func (m *AuthManager) deletePending(id string){m.mu.Lock();delete(m.pending,id);m.mu.Unlock()}

func trustedHuyaHost(host string)bool{
	host=strings.ToLower(strings.TrimSuffix(host,"."))
	return host=="huya.com"||strings.HasSuffix(host,".huya.com")
}

func parseHuyaDomainURLs(raw json.RawMessage)[]string{
	var urls []string
	if json.Unmarshal(raw,&urls)==nil{return urls}
	var objects []map[string]any
	if json.Unmarshal(raw,&objects)!=nil{return nil}
	for _,object:=range objects{for _,value:=range object{if s,ok:=value.(string);ok&&(strings.HasPrefix(s,"https://")||strings.HasPrefix(s,"http://")){urls=append(urls,s)}}}
	return urls
}

func extractHuyaIdentity(cookies []*http.Cookie)(uid,name,avatar string){
	for _,cookie:=range cookies{
		switch strings.ToLower(cookie.Name){
		case "yyuid":uid=cookie.Value
		case "udb_n","username":if name==""{if decoded,err:=url.QueryUnescape(cookie.Value);err==nil{name=decoded}else{name=cookie.Value}}
		case "avatar","udb_avatar":avatar=cookie.Value
		}
	}
	return
}


var (
	huyaProfileBoxPattern = regexp.MustCompile(`(?is)<[^>]+\bclass\s*=\s*["'][^"']*\bpodcast-box\b[^"']*["'][^>]*>`)
	huyaProfileIntroPattern = regexp.MustCompile(`(?is)<[^>]+\bclass\s*=\s*["'][^"']*\bpodcast-info-intro\b[^"']*["'][^>]*>`)
	huyaProfileImagePattern = regexp.MustCompile(`(?is)<img\b[^>]*\b(src|data-src)\s*=\s*["']([^"']+)["'][^>]*>`)
	huyaProfileHeadingPattern = regexp.MustCompile(`(?is)<h2\b[^>]*>(.*?)</h2>`)
	huyaHTMLTagPattern = regexp.MustCompile(`(?is)<[^>]+>`)
)

// fetchHuyaUserProfile reads the public profile page used by Huya's mobile
// client. The account cookie jar is reused so Huya can return the logged-in
// user's profile where required.
func (m *AuthManager) fetchHuyaUserProfile(ctx context.Context, client *http.Client, uid,cookie string) (string,string,error) {
	endpoint := "https://m.huya.com/video/u/" + url.PathEscape(uid)
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint,nil)
	if err!=nil{return "","",err}
	req.Header.Set("User-Agent",huyaUserAgent)
	req.Header.Set("Referer","https://m.huya.com/")
	req.Header.Set("Accept","text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	if cookie!=""{req.Header.Set("Cookie",cookie)}
	resp,err:=client.Do(req)
	if err!=nil{return "","",err}
	defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return "","",fmt.Errorf("虎牙用户资料页面返回 HTTP %d",resp.StatusCode)}
	body,err:=io.ReadAll(io.LimitReader(resp.Body,huyaRequestLimit))
	if err!=nil{return "","",err}
	name,avatar:=parseHuyaUserProfile(string(body))
	if name==""&&avatar==""{return "","",errors.New("虎牙用户资料页面未包含昵称和头像")}
	return name,avatar,nil
}

func parseHuyaUserProfile(page string)(name,avatar string){
	if box:=huyaProfileBoxPattern.FindStringIndex(page);box!=nil{
		section:=page[box[0]:]
		if len(section)>4096{section=section[:4096]}
		if match:=huyaProfileImagePattern.FindStringSubmatch(section);len(match)>2{
			avatar=strings.TrimSpace(html.UnescapeString(match[2]))
			if strings.HasPrefix(avatar,"//"){avatar="https:"+avatar}
			if strings.HasPrefix(strings.ToLower(avatar),"http://"){avatar="https:"+avatar[len("http://"): ]}
			if parsed,err:=url.Parse(avatar);err!=nil||(parsed.Scheme!="https"&&parsed.Scheme!="http")||parsed.Host==""{avatar=""}
		}
	}
	if intro:=huyaProfileIntroPattern.FindStringIndex(page);intro!=nil{
		section:=page[intro[0]:]
		if len(section)>4096{section=section[:4096]}
		if match:=huyaProfileHeadingPattern.FindStringSubmatch(section);len(match)>1{
			name=html.UnescapeString(huyaHTMLTagPattern.ReplaceAllString(match[1],""))
			name=strings.TrimSpace(strings.Join(strings.Fields(name)," "))
		}
	}
	return
}

func formatHuyaCookies(cookies []*http.Cookie)string{
	seen:=map[string]string{}
	for _,cookie:=range cookies{if cookie.Name!=""&&cookie.Value!=""{seen[cookie.Name]=cookie.Value}}
	parts:=make([]string,0,len(seen))
	for key,value:=range seen{parts=append(parts,key+"="+value)}
	// Deterministic cookie ordering simplifies diagnostics and tests.
	sortStrings(parts)
	return strings.Join(parts,"; ")
}

func sortStrings(values []string){
	for i:=1;i<len(values);i++{for j:=i;j>0&&values[j]<values[j-1];j--{values[j],values[j-1]=values[j-1],values[j]}}
}

func mustURL(raw string)*url.URL{u,_:=url.Parse(raw);return u}
func randomHuyaID()string{var b [16]byte;if _,err:=rand.Read(b[:]);err!=nil{return fmt.Sprintf("%d",time.Now().UnixNano())};return hex.EncodeToString(b[:])}
func firstHuyaString(values ...string)string{for _,v:=range values{if strings.TrimSpace(v)!=""{return strings.TrimSpace(v)}};return ""}
func safeHuyaMessage(value string)string{value=strings.TrimSpace(value);if value==""{return "未知错误"};if len(value)>180{return value[:180]};return value}
