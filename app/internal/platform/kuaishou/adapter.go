package kuaishou

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

const (
	kuaishouUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
	roomPageTimeout = 20 * time.Second
	socketHeartbeat = 20 * time.Second
)

var initialStatePattern = regexp.MustCompile(`(?s)window\.__INITIAL_STATE__\s*=\s*(.*?);`)

type Adapter struct {
	auth *AuthManager
	client *http.Client

	mu sync.Mutex
	writeMu sync.Mutex
	roomID string
	conn *websocket.Conn
	runCancel context.CancelFunc
	runDone chan struct{}
	failureHandler func(error)
}

type roomConnectionInfo struct {
	roomID string
	liveStreamID string
	token string
	websocketURLs []string
	expTag string
	attach string
	pageID string
	cookie string
}

func NewAdapter(auth *AuthManager, roomID string) (*Adapter,error) {
	if auth==nil { return nil,errors.New("快手登录管理器不能为空") }
	normalized,err:=config.NormalizeKuaishouRoomID(roomID)
	if err!=nil{return nil,err}
	return &Adapter{auth:auth,roomID:normalized,client:&http.Client{Timeout:roomPageTimeout}},nil
}

func (a *Adapter) ID() string { return "kuaishou" }

func (a *Adapter) SetConnectionFailureHandler(handler func(error)) {
	if a==nil{return}
	a.mu.Lock();a.failureHandler=handler;a.mu.Unlock()
}

func (a *Adapter) SetRoomID(roomID string) error {
	if a==nil{return errors.New("快手连接适配器不可用")}
	normalized,err:=config.NormalizeKuaishouRoomID(roomID)
	if err!=nil{return err}
	a.mu.Lock();defer a.mu.Unlock()
	if a.runCancel!=nil{return errors.New("快手直播间连接期间不能修改房间号")}
	a.roomID=normalized
	return nil
}

func (a *Adapter) RoomID() string {
	if a==nil{return ""}
	a.mu.Lock();defer a.mu.Unlock();return a.roomID
}

func (a *Adapter) Connect(ctx context.Context) error {
	if a==nil || a.auth==nil{return errors.New("快手连接适配器不可用")}
	a.mu.Lock()
	if a.runCancel!=nil { a.mu.Unlock();return nil }
	roomID:=a.roomID
	a.mu.Unlock()
	if roomID=="" { return errors.New("请先填写要连接的快手直播间号或直播间链接") }
	credentials,err:=a.auth.LoadCredentials()
	if err!=nil{return fmt.Errorf("读取快手登录凭据失败：%w",err)}
	conn,err:=a.connectOnce(ctx,roomID,credentials.Cookie)
	if err!=nil{return err}
	runCtx,cancel:=context.WithCancel(context.Background())
	done:=make(chan struct{})
	a.mu.Lock()
	if a.runCancel!=nil {
		a.mu.Unlock();cancel();_ = conn.Close(websocket.StatusNormalClosure,"duplicate connection");return nil
	}
	a.conn=conn;a.runCancel=cancel;a.runDone=done
	a.mu.Unlock()
	go a.run(runCtx,roomID,conn,done)
	return nil
}

func (a *Adapter) Disconnect(ctx context.Context) error {
	if a==nil{return nil}
	a.mu.Lock()
	cancel:=a.runCancel
	conn:=a.conn
	done:=a.runDone
	a.runCancel=nil;a.conn=nil;a.runDone=nil
	a.mu.Unlock()
	if cancel==nil{return nil}
	cancel()
	if conn!=nil{_ = conn.Close(websocket.StatusNormalClosure,"user disconnected")}
	if done!=nil {
		select { case <-done: case <-ctx.Done(): return ctx.Err() }
	}
	return nil
}

func (a *Adapter) run(ctx context.Context,roomID string,initial *websocket.Conn,done chan struct{}) {
	defer close(done)
	defer func(){
		a.mu.Lock()
		if a.runDone==done { a.runCancel=nil;a.conn=nil;a.runDone=nil }
		a.mu.Unlock()
	}()
	conn:=initial
	for {
		err:=a.readUntilClosed(ctx,conn)
		if ctx.Err()!=nil { _=conn.Close(websocket.StatusNormalClosure,"connection stopped");return }
		_ = conn.Close(websocket.StatusGoingAway,"reconnecting")
		a.mu.Lock();if a.conn==conn{a.conn=nil};a.mu.Unlock()

		var lastErr error
		reconnected:=false
		for attempt:=0;attempt<5;attempt++ {
			delay:=[]time.Duration{2*time.Second,5*time.Second,10*time.Second,20*time.Second,30*time.Second}[attempt]
			timer:=time.NewTimer(delay)
			select { case <-ctx.Done(): timer.Stop();return;case <-timer.C: }
			credentials,loadErr:=a.auth.LoadCredentials()
			if loadErr!=nil { lastErr=loadErr;continue }
			next,dialErr:=a.connectOnce(ctx,roomID,credentials.Cookie)
			if dialErr!=nil { lastErr=dialErr;continue }
			conn=next
			a.mu.Lock()
			if ctx.Err()==nil { a.conn=conn;reconnected=true }
			a.mu.Unlock()
			if reconnected{break}
			_ = conn.Close(websocket.StatusNormalClosure,"connection stopped")
			return
		}
		if !reconnected {
			if lastErr==nil{lastErr=err}
			a.mu.Lock();handler:=a.failureHandler;a.mu.Unlock()
			if handler!=nil && ctx.Err()==nil{handler(fmt.Errorf("快手直播连接重试失败：%w",lastErr))}
			return
		}
	}
}

func (a *Adapter) readUntilClosed(ctx context.Context,conn *websocket.Conn) error {
	heartbeatCtx,cancel:=context.WithCancel(ctx)
	heartbeatDone:=make(chan struct{})
	go func(){
		defer close(heartbeatDone)
		ticker:=time.NewTicker(socketHeartbeat);defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():return
			case <-ticker.C:
				if err:=a.writeSocketMessage(heartbeatCtx,conn,1,encodeVarintField(nil,1,uint64(time.Now().UnixMilli())));err!=nil{
					_ = conn.Close(websocket.StatusGoingAway,"heartbeat failed");return
				}
			}
		}
	}()
	for {
		_,_,err:=conn.Read(ctx)
		if err!=nil{cancel();<-heartbeatDone;return err}
		// The socket is intentionally only maintained here. Event frames are
		// not decoded or published until the separate event integration stage.
	}
}

func (a *Adapter) connectOnce(ctx context.Context,roomID,cookie string)(*websocket.Conn,error) {
	info,err:=a.fetchRoomConnectionInfo(ctx,roomID,cookie)
	if err!=nil{return nil,err}
	headers:=http.Header{}
	headers.Set("User-Agent",kuaishouUserAgent)
	headers.Set("Origin","https://live.kuaishou.com")
	headers.Set("Referer","https://live.kuaishou.com/u/"+roomID)
	if cookie!=""{headers.Set("Cookie",cookie)}
	// 首选直播页面动态返回的节点；旧版页面可能返回 https://livejs.kuaishou.com/groupN，
	// 将其转换为当前公开实现使用的 WSS 节点格式，并保留服务端原始候选作为最后回退。
	endpoints:=expandWebsocketEndpoints(info.websocketURLs)
	var lastErr error
	tryEndpoints:=func(candidates []string) *websocket.Conn {
		for _,endpoint:=range candidates {
			if err:=validateWebsocketURL(endpoint);err!=nil{lastErr=err;continue}
			dialCtx,cancel:=context.WithTimeout(ctx,8*time.Second)
			conn,_,dialErr:=websocket.Dial(dialCtx,endpoint,&websocket.DialOptions{HTTPHeader:headers})
			cancel()
			if dialErr!=nil{lastErr=fmt.Errorf("%s: %w",endpoint,dialErr);continue}
			payload:=[]byte{}
			payload=encodeStringField(payload,1,info.token)
			payload=encodeStringField(payload,2,info.liveStreamID)
			payload=encodeVarintField(payload,3,0)
			payload=encodeVarintField(payload,4,0)
			payload=encodeStringField(payload,5,info.expTag)
			payload=encodeStringField(payload,6,info.attach)
			payload=encodeStringField(payload,7,info.pageID)
			if writeErr:=a.writeSocketMessage(ctx,conn,200,payload);writeErr!=nil{
				_ = conn.Close(websocket.StatusGoingAway,"join failed");lastErr=writeErr;continue
			}
			return conn
		}
		return nil
	}
	if conn:=tryEndpoints(endpoints);conn!=nil{return conn,nil}
	// 页面缓存的地址可能已经失效；重新请求官方 websocketinfo 获取最新节点后再试一次。
	fresh,freshErr:=a.fetchWebsocketInfo(ctx,roomID,info.liveStreamID,cookie)
	if freshErr==nil {
		if fresh.token!=""{info.token=fresh.token}
		if conn:=tryEndpoints(expandWebsocketEndpoints(fresh.urls));conn!=nil{return conn,nil}
	} else if lastErr==nil { lastErr=freshErr }
	if lastErr==nil{lastErr=errors.New("快手未返回可用的 WebSocket 地址")}
	return nil,fmt.Errorf("连接快手直播 WebSocket 失败：%w",lastErr)
}

func (a *Adapter) writeSocketMessage(ctx context.Context,conn *websocket.Conn,payloadType int,payload []byte) error {
	outer:=encodeVarintField(nil,1,uint64(payloadType))
	outer=encodeBytesField(outer,3,payload)
	a.writeMu.Lock();defer a.writeMu.Unlock()
	return conn.Write(ctx,websocket.MessageBinary,outer)
}

func (a *Adapter) fetchRoomConnectionInfo(ctx context.Context,roomID,cookie string)(roomConnectionInfo,error) {
	pageURL:="https://live.kuaishou.com/u/"+url.PathEscape(roomID)
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,pageURL,nil)
	if err!=nil{return roomConnectionInfo{},err}
	setHeaders(req);req.Header.Set("Accept","text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	if cookie!=""{req.Header.Set("Cookie",cookie)}
	resp,err:=a.client.Do(req)
	if err!=nil{return roomConnectionInfo{},fmt.Errorf("读取快手直播间页面失败：%w",err)}
	defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return roomConnectionInfo{},fmt.Errorf("快手直播间页面返回 HTTP %d",resp.StatusCode)}
	body,err:=io.ReadAll(io.LimitReader(resp.Body,12<<20))
	if err!=nil{return roomConnectionInfo{},err}
	match:=initialStatePattern.FindSubmatch(body)
	if len(match)<2{return roomConnectionInfo{},errors.New("快手直播间页面没有返回直播状态数据")}
	stateText:=bytes.ReplaceAll(match[1],[]byte("undefined"),[]byte("null"))
	var state map[string]any
	if err:=json.Unmarshal(stateText,&state);err!=nil{return roomConnectionInfo{},fmt.Errorf("解析快手直播间状态失败：%w",err)}
	liveRoom,_:=state["liveroom"].(map[string]any)
	if liveRoom==nil{return roomConnectionInfo{},errors.New("快手直播间状态结构不完整")}
	playList,_:=liveRoom["playList"].([]any)
	var selected map[string]any
	for _,item:=range playList {
		room,_:=item.(map[string]any);if room==nil{continue}
		author,_:=room["author"].(map[string]any)
		if stringValue(author["id"])==roomID && liveStreamID(room)!="" { selected=room;break }
		if selected==nil && liveStreamID(room)!="" { selected=room }
	}
	if selected==nil{return roomConnectionInfo{},errors.New("快手直播间当前未开播，无法建立直播连接")}
	stream,_:=selected["liveStream"].(map[string]any)
	streamID:=stringValue(stream["id"])
	token:=stringValue(liveRoom["token"])
	urls:=stringSlice(liveRoom["websocketUrls"])
	websocketInfo,_:=selected["websocketInfo"].(map[string]any)
	if token==""{token=stringValue(websocketInfo["token"])}
	if len(urls)==0{urls=stringSlice(websocketInfo["websocketUrls"]);if len(urls)==0{urls=stringSlice(websocketInfo["webSocketAddresses"])}}
	if token==""||len(urls)==0 {
		info,infoErr:=a.fetchWebsocketInfo(ctx,roomID,streamID,cookie)
		if infoErr==nil {
			if token==""{token=info.token}
			if len(urls)==0{urls=info.urls}
		}
	}
	if token==""||len(urls)==0{return roomConnectionInfo{},errors.New("快手直播间未提供有效的 WebSocket 连接凭据")}
	return roomConnectionInfo{
		roomID:roomID,liveStreamID:streamID,token:token,websocketURLs:urls,
		expTag:stringValue(stream["expTag"]),attach:stringValue(selected["expTag"]),
		pageID:generatePageID(),cookie:cookie,
	},nil
}

func liveStreamID(room map[string]any) string {
	stream,_:=room["liveStream"].(map[string]any)
	return stringValue(stream["id"])
}

func (a *Adapter) fetchWebsocketInfo(ctx context.Context,roomID,streamID,cookie string)(struct{token string;urls []string},error) {
	result:=struct{token string;urls []string}{}
	endpoint,err:=url.Parse("https://live.kuaishou.com/live_api/liveroom/websocketinfo")
	if err!=nil{return result,err}
	query:=endpoint.Query();query.Set("liveStreamId",streamID);endpoint.RawQuery=query.Encode()
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint.String(),nil)
	if err!=nil{return result,err}
	setHeaders(req);req.Header.Set("Accept","application/json, text/plain, */*")
	req.Header.Set("Referer","https://live.kuaishou.com/u/"+roomID)
	if cookie!=""{req.Header.Set("Cookie",cookie)}
	req.Header.Set("Kww",resolveKww(cookie))
	resp,err:=a.client.Do(req)
	if err!=nil{return result,err}
	defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return result,fmt.Errorf("快手 WebSocket 信息接口返回 HTTP %d",resp.StatusCode)}
	var payload map[string]any
	if err:=json.NewDecoder(io.LimitReader(resp.Body,2<<20)).Decode(&payload);err!=nil{return result,err}
	data,_:=payload["data"].(map[string]any)
	if data==nil{return result,apiError(payload,"快手 WebSocket 信息响应缺少 data")}
	result.token=stringValue(data["token"])
	result.urls=stringSlice(data["websocketUrls"])
	if len(result.urls)==0{result.urls=stringSlice(data["webSocketAddresses"])}
	return result,nil
}

func expandWebsocketEndpoints(rawURLs []string) []string {
	seen:=make(map[string]struct{})
	result:=make([]string,0,len(rawURLs)*3)
	add:=func(value string) {
		value=strings.TrimSpace(value)
		if value==""{return}
		if _,ok:=seen[value];ok{return}
		seen[value]=struct{}{}
		result=append(result,value)
	}
	for _,raw:=range rawURLs {
		u,err:=url.Parse(strings.TrimSpace(raw))
		if err!=nil||u.Hostname()==""{continue}
		host:=strings.ToLower(u.Hostname())
		path:=u.EscapedPath()
		if host=="livejs.kuaishou.com" {
			// 旧地址形如 /group8；节点编号仍由官方返回值决定，不固定写死某个组。
			group:=strings.Trim(strings.TrimSpace(path),"/")
			if group!="" {
				add("wss://livejs-ws-"+group+".gifshow.com/websocket")
				add("wss://livejs-ws.kuaishou.cn/websocket")
				// 保留服务端旧地址作为最后回退；该域名可能已不再提供可解析节点。
				add("wss://"+host+"/"+group)
			} else {
				add("wss://livejs-ws.kuaishou.cn/websocket")
			}
			continue
		}
		if u.Scheme=="https" { u.Scheme="wss" }
		if u.Scheme=="http" { u.Scheme="ws" }
		if u.Scheme=="wss" && (strings.HasSuffix(host,".gifshow.com")||host=="livejs-ws.kuaishou.cn") && (path==""||path=="/") {
			u.Path="/websocket"
		}
		add(u.String())
	}
	return result
}

func validateWebsocketURL(raw string) error {
	u,err:=url.Parse(raw)
	if err!=nil||u.Scheme!="wss"||u.User!=nil{return errors.New("快手 WebSocket 地址无效")}
	host:=strings.ToLower(u.Hostname())
	allowed:=host=="kuaishou.com"||strings.HasSuffix(host,".kuaishou.com")||
		host=="kuaishou.cn"||strings.HasSuffix(host,".kuaishou.cn")||
		host=="gifshow.com"||strings.HasSuffix(host,".gifshow.com")
	if !allowed{return errors.New("快手 WebSocket 地址不是官方域名")}
	return nil
}

func resolveKww(cookie string) string {
	for _,part:=range strings.Split(cookie,";") {
		name,value,ok:=strings.Cut(strings.TrimSpace(part),"=")
		if ok&&name=="kwfv1"&&value!="" {
			if decoded,err:=url.PathUnescape(value);err==nil{value=decoded}
			return value+"###ssrc"
		}
	}
	return generateKww()
}

func generateKww() string {
	const key="K8wm5PvY9nX7qJc2"
	const alphabet="ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var random [8]byte
	for i:=range random {
		n,err:=rand.Int(rand.Reader,big.NewInt(int64(len(alphabet))))
		if err!=nil{return ""}
		random[i]=alphabet[n.Int64()]
	}
	plain:=[]byte(fmt.Sprintf("%d|%s",time.Now().UnixMilli(),string(random[:])))
	padding:=aes.BlockSize-len(plain)%aes.BlockSize
	plain=append(plain,bytes.Repeat([]byte{byte(padding)},padding)...)
	block,err:=aes.NewCipher([]byte(key));if err!=nil{return ""}
	encrypted:=make([]byte,len(plain))
	cipher.NewCBCEncrypter(block,[]byte(key)).CryptBlocks(encrypted,plain)
	return base64.StdEncoding.EncodeToString(encrypted)+"###ssrd"
}

func generatePageID() string {
	const alphabet = "useandom-26T198340PX75pxJACKVERYMINDBUSHWOLF_GQZbfghjklqvwyzrict"
	var result strings.Builder
	result.Grow(16)
	for i:=0;i<16;i++ {
		index,err:=rand.Int(rand.Reader,big.NewInt(int64(len(alphabet))))
		if err!=nil{return fmt.Sprintf("%016x",time.Now().UnixNano())}
		result.WriteByte(alphabet[index.Int64()])
	}
	return result.String()
}

func encodeVarintField(dst []byte,field int,value uint64) []byte {
	dst=appendVarint(dst,uint64(field<<3))
	return appendVarint(dst,value)
}
func encodeStringField(dst []byte,field int,value string) []byte {
	return encodeBytesField(dst,field,[]byte(value))
}
func encodeBytesField(dst []byte,field int,value []byte) []byte {
	dst=appendVarint(dst,uint64(field<<3|2))
	dst=appendVarint(dst,uint64(len(value)))
	return append(dst,value...)
}
func appendVarint(dst []byte,value uint64) []byte {
	for value>=0x80 { dst=append(dst,byte(value)|0x80);value>>=7 }
	return append(dst,byte(value))
}
func stringSlice(value any) []string {
	items,_:=value.([]any);result:=make([]string,0,len(items))
	for _,item:=range items { if text:=stringValue(item);text!=""{result=append(result,text)} }
	return result
}
var _ interface{ ID() string; Connect(context.Context) error; Disconnect(context.Context) error } = (*Adapter)(nil)
