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
func (s *memoryCredentialStore) Save(data []byte) error { s.data=append([]byte(nil),data...); return nil }
func (s *memoryCredentialStore) Load() ([]byte,error) { if len(s.data)==0{return nil,ErrCredentialNotFound}; return append([]byte(nil),s.data...),nil }
func (s *memoryCredentialStore) Delete() error { s.data=nil; return nil }

type rewriteTransport struct { target string }
func (t rewriteTransport) RoundTrip(req *http.Request)(*http.Response,error) {
	clone:=req.Clone(req.Context())
	u:=*req.URL
	u.Scheme="http"
	u.Host=strings.TrimPrefix(t.target,"http://")
	clone.URL=&u
	return http.DefaultTransport.RoundTrip(clone)
}

func TestQRCodeLoginExchangesAndStoresLiveSession(t *testing.T) {
	qrPNG,err:=qrcode.Encode("https://id.kuaishou.com/qr/test",qrcode.Medium,180)
	if err!=nil{t.Fatal(err)}
	imageData:=base64.StdEncoding.EncodeToString(qrPNG)
	var server *httptest.Server
	server=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch r.URL.Path {
		case "/rest/c/infra/ks/qr/start":
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1,"qrLoginToken":"qr-token","qrLoginSignature":"qr-signature","imageData":imageData})
		case "/rest/c/infra/ks/qr/scanResult":
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1})
		case "/rest/c/infra/ks/qr/acceptResult":
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1,"qrToken":"confirmed-qr-token"})
		case "/pass/kuaishou/login/qr/callback":
			if !strings.Contains(r.FormValue("qrToken"),"confirmed-qr-token"){t.Errorf("missing QR token")}
			http.SetCookie(w,&http.Cookie{Name:"passToken",Value:"pass-secret",Path:"/"})
			http.SetCookie(w,&http.Cookie{Name:"did",Value:"device-id",Path:"/"})
			http.SetCookie(w,&http.Cookie{Name:"userId",Value:"user-123",Path:"/"})
			http.SetCookie(w,&http.Cookie{Name:"kwfv1",Value:"valid-webweapon-snapshot",Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1})
		case "/":
			http.SetCookie(w,&http.Cookie{Name:"clientid",Value:"client-id",Path:"/"})
			_,_=w.Write([]byte("ok"))
		case "/graphql":
			if r.Method != http.MethodPost { t.Errorf("GraphQL method = %s, want POST", r.Method) }
			if !strings.Contains(r.Header.Get("Cookie"), "userId=user-123") { t.Errorf("current-user profile request missing login cookie") }
			if r.Header.Get("Origin") != "https://www.kuaishou.com" || r.Header.Get("Referer") != kuaishouProfileReferer {
				t.Errorf("unexpected GraphQL origin/referer: %q / %q", r.Header.Get("Origin"), r.Header.Get("Referer"))
			}
			if got := r.Header.Get("Kww"); got != "valid-webweapon-snapshot" { t.Errorf("GraphQL Kww = %q, want the unchanged kwfv1 snapshot", got) }
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil { t.Errorf("decode GraphQL request: %v", err) }
			if request["operationName"] != "userInfoQuery" || request["query"] != kuaishouUserInfoQuery {
				t.Errorf("unexpected Catbus userInfoQuery contract: %#v", request)
			}
			variables, _ := request["variables"].(map[string]any)
			if len(variables) != 0 { t.Errorf("userInfoQuery variables = %#v, want empty", variables) }
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"userInfo": map[string]any{
				"id": "user-123", "name": "测试快手账号", "avatar": "https://static.example/avatar.jpg", "eid": "creator-eid", "userId": "user-123",
			}}})
		case "/pass/kuaishou/login/passToken":
			if !strings.Contains(r.Header.Get("Cookie"),"passToken=pass-secret"){t.Errorf("passToken cookie missing: %q",r.Header.Get("Cookie"))}
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1,"authToken":"auth-secret"})
		case "/rest/infra/sts":
			if r.URL.Query().Get("authToken")!="auth-secret"{t.Errorf("authToken missing")}
			http.SetCookie(w,&http.Cookie{Name:"kuaishou.live.web_st",Value:"web-st-secret",Path:"/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"result":1})
		default:
			http.NotFound(w,r)
		}
	}))
	defer server.Close()
	client:=server.Client()
	client.Transport=rewriteTransport{target:server.URL}
	store:=&memoryCredentialStore{}
	manager,err:=NewAuthManager(store,client)
	if err!=nil{t.Fatal(err)}

	session,err:=manager.BeginLogin(context.Background())
	if err!=nil{t.Fatal(err)}
	if !strings.HasPrefix(session.QRCodeDataURL,"data:image/png;base64,"){t.Fatalf("invalid QR image data URL: %q",session.QRCodeDataURL)}

	status,err:=manager.PollLogin(context.Background(),session.ID)
	if err!=nil || status.Status!="scanned"{t.Fatalf("scan poll: %#v, %v",status,err)}
	status,err=manager.PollLogin(context.Background(),session.ID)
	if err!=nil || status.Status!="success"{t.Fatalf("accept poll: %#v, %v",status,err)}
	if status.Account==nil || status.Account.UID!="user-123" || status.Account.Name!="测试快手账号" || status.Account.Avatar!="https://static.example/avatar.jpg" || !status.Account.IsLogin{t.Fatalf("unexpected account: %#v",status.Account)}

	var credentials Credentials
	if err:=json.Unmarshal(store.data,&credentials);err!=nil{t.Fatal(err)}
	if credentials.Name!="测试快手账号" || credentials.Avatar!="https://static.example/avatar.jpg"{t.Fatalf("profile was not persisted: %#v",credentials)}
	if credentials.UID!="user-123" || !strings.Contains(credentials.Cookie,"kuaishou.live.web_st=web-st-secret") || !strings.Contains(credentials.Cookie,"passToken=pass-secret"){t.Fatalf("incomplete credentials stored: %#v",credentials)}
	account,err:=manager.CurrentAccount(context.Background())
	if err!=nil || account==nil || account.UID!="user-123" || account.Name!="测试快手账号" || account.Avatar!="https://static.example/avatar.jpg"{t.Fatalf("stored account read failed: %#v, %v",account,err)}
}

func TestExpiredQRCodeClearsPendingSession(t *testing.T) {
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		_ = json.NewEncoder(w).Encode(map[string]any{"result":707,"error_msg":"expired"})
	}))
	defer server.Close()
	client:=server.Client()
	client.Transport=rewriteTransport{target:server.URL}
	manager,err:=NewAuthManager(&memoryCredentialStore{},client)
	if err!=nil{t.Fatal(err)}
	manager.pending["expired"]=pendingLogin{token:"token",signature:"signature",expiresAt:manager.now().Add(60_000_000_000)}
	status,err:=manager.PollLogin(context.Background(),"expired")
	if err!=nil || status.Status!="expired"{t.Fatalf("got %#v, %v",status,err)}
	if _,ok:=manager.pending["expired"];ok{t.Fatal("expired session was not removed")}
}

func TestLogoutDeletesCredentialsAndPendingSessions(t *testing.T) {
	store:=&memoryCredentialStore{data:[]byte(`{"cookie":"secret","uid":"1"}`)}
	manager,err:=NewAuthManager(store,nil)
	if err!=nil{t.Fatal(err)}
	manager.pending["active"]=pendingLogin{token:"x",signature:"y"}
	if err:=manager.Logout();err!=nil{t.Fatal(err)}
	if _,err:=store.Load();!errors.Is(err,ErrCredentialNotFound){t.Fatalf("credentials still exist: %v",err)}
	if len(manager.pending)!=0{t.Fatal("pending QR sessions were not cleared")}
}
