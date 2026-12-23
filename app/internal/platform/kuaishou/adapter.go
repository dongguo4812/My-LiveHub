package kuaishou

import (
	"bytes"
	"sort"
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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

const (
	kuaishouUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
	roomPageTimeout = 20 * time.Second
	socketHeartbeat = 20 * time.Second
	kuaishouLiveStatusPollInterval = 5 * time.Second
)

var errKuaishouRoomOffline = errors.New("快手直播间当前未开播")

var initialStatePattern = regexp.MustCompile(`(?s)window\.__INITIAL_STATE__\s*=\s*(.*?);`)

type Adapter struct {
	auth *AuthManager
	client *http.Client
	events *eventstream.Buffer
	mediaCatalog *resource.Catalog

	mu sync.Mutex
	writeMu sync.Mutex
	giftMu sync.RWMutex
	giftCatalog map[int]kuaishouGiftInfo
	roomID string
	ownerPlatformID string
	conn *websocket.Conn
	runCancel context.CancelFunc
	runDone chan struct{}
	failureHandler func(error)
	liveStatus string
	liveStatusHandler func()
}

type roomConnectionInfo struct {
	roomID string
	ownerPlatformID string
	liveStreamID string
	token string
	websocketURLs []string
	expTag string
	attach string
	pageID string
	cookie string
}

func NewAdapter(auth *AuthManager, roomID string, events *eventstream.Buffer, catalogs ...*resource.Catalog) (*Adapter,error) {
	if auth==nil { return nil,errors.New("快手登录管理器不能为空") }
	if events==nil { return nil,errors.New("共享直播事件队列不能为空") }
	normalized,err:=config.NormalizeKuaishouRoomID(roomID)
	if err!=nil{return nil,err}
	adapter := &Adapter{auth:auth,roomID:normalized,client:&http.Client{Timeout:roomPageTimeout},events:events,giftCatalog:make(map[int]kuaishouGiftInfo)}
	if len(catalogs) > 0 { adapter.mediaCatalog = catalogs[0] }
	return adapter,nil
}


 // ResolveFanMedal turns the current WebCommentFeed senderState into scoped
 // evidence. The owner identity is captured from the same room connection;
 // a level alone is never sufficient.
func (a *Adapter) ResolveFanMedal(ctx context.Context, event eventstream.Event) (platform.FanMedalEvidence, error) {
	if a == nil { return platform.FanMedalEvidence{}, errors.New("快手粉丝牌验证器不可用") }
	if event.PlatformID != "kuaishou" || event.Source != "live" || event.Type != "danmaku" {
		return platform.FanMedalEvidence{}, errors.New("事件不是当前快手直播弹幕")
	}
	a.mu.Lock()
	roomID := a.roomID
	ownerID := strings.TrimSpace(a.ownerPlatformID)
	connected := a.runCancel != nil
	a.mu.Unlock()
	roomNumber, err := strconv.Atoi(roomID)
	if err != nil || roomNumber <= 0 || event.RoomID != roomNumber {
		return platform.FanMedalEvidence{}, errors.New("快手事件不属于当前连接房间")
	}
	if !connected || ownerID == "" {
		return platform.FanMedalEvidence{}, errors.New("无法确认当前快手房间主播身份")
	}
	userID := strings.TrimSpace(event.PlatformUserID)
	if userID == "" || event.FanMedalLevel < 1 || strings.TrimSpace(event.FanMedalName) == "" {
		return platform.FanMedalEvidence{}, nil
	}
	return platform.FanMedalEvidence{
		PlatformID: "kuaishou", RoomID: roomNumber, UserID: userID,
		OwnerID: ownerID, Present: true, Verified: true,
		Level: event.FanMedalLevel, Name: event.FanMedalName,
	}, nil
}

func (a *Adapter) ID() string { return "kuaishou" }

func (a *Adapter) DisplayName() string { return "快手" }

func (a *Adapter) RoomIdentifier() string { return a.RoomID() }

func (a *Adapter) Capabilities() platform.PlatformCapabilities {
	return platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{
		{Type: "danmaku", Label: "弹幕"},
		{Type: "gift", Label: "礼物"},
		{Type: "like", Label: "点赞"},
		{Type: "follow", Label: "关注"},
		{Type: "welcome", Label: "欢迎进场"},
		{Type: "share", Label: "分享直播间"},
	}}
}

func (a *Adapter) SetConnectionFailureHandler(handler func(error)) {
	if a==nil{return}
	a.mu.Lock();a.failureHandler=handler;a.mu.Unlock()
}

func (a *Adapter) SetLiveStatusChangeHandler(handler func()) {
	if a==nil{return}
	a.mu.Lock();a.liveStatusHandler=handler;a.mu.Unlock()
}

func (a *Adapter) LiveStatus() string {
	if a==nil{return "unknown"}
	a.mu.Lock();defer a.mu.Unlock()
	if a.liveStatus=="" { return "unknown" }
	return a.liveStatus
}

func (a *Adapter) setLiveStatus(status string) {
	if a==nil{return}
	a.mu.Lock()
	changed:=a.liveStatus!=status
	a.liveStatus=status
	handler:=a.liveStatusHandler
	a.mu.Unlock()
	if changed && handler!=nil { handler() }
}

func (a *Adapter) SetRoomID(roomID string) error {
	if a==nil{return errors.New("快手连接适配器不可用")}
	normalized,err:=config.NormalizeKuaishouRoomID(roomID)
	if err!=nil{return err}
	a.mu.Lock();defer a.mu.Unlock()
	if a.runCancel!=nil{return errors.New("快手直播间连接期间不能修改房间号")}
	a.roomID=normalized
	a.ownerPlatformID=""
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
	if err!=nil && !errors.Is(err,errKuaishouRoomOffline) { return err }
	if errors.Is(err,errKuaishouRoomOffline) { conn=nil; a.setLiveStatus("offline") } else { a.setLiveStatus("live") }
	runCtx,cancel:=context.WithCancel(context.Background())
	done:=make(chan struct{})
	a.mu.Lock()
	if a.runCancel!=nil {
		a.mu.Unlock();cancel();_ = conn.Close(websocket.StatusNormalClosure,"duplicate connection");return nil
	}
	a.conn=conn;a.runCancel=cancel;a.runDone=done
	a.mu.Unlock()
	go a.refreshGiftCatalog(runCtx, credentials.Cookie, roomID)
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
	a.setLiveStatus("unknown")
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
		if conn==nil {
			var waitErr error
			conn,waitErr=a.waitForLive(ctx,roomID,true)
			if waitErr!=nil {
				if ctx.Err()==nil {
					a.mu.Lock();handler:=a.failureHandler;a.mu.Unlock()
					if handler!=nil { handler(fmt.Errorf("快手直播状态监测失败：%w",waitErr)) }
				}
				return
			}
		}
		_ = a.readUntilClosed(ctx,conn,roomID)
		if ctx.Err()!=nil { _=conn.Close(websocket.StatusNormalClosure,"connection stopped");return }
		_ = conn.Close(websocket.StatusGoingAway,"reconnecting")
		a.mu.Lock();if a.conn==conn{a.conn=nil};a.mu.Unlock()
		a.setLiveStatus("unknown")
		conn=nil
		// The stream may have ended normally. Keep the platform connection
		// alive and wait for the next broadcast instead of failing the account.
	}
}

// waitForLive retries the room page until a live stream is available. The
// WebSocket credentials are only issued while the room is broadcasting.
func (a *Adapter) waitForLive(ctx context.Context,roomID string,waitBeforeFirstAttempt bool)(*websocket.Conn,error) {
	if waitBeforeFirstAttempt {
		timer:=time.NewTimer(kuaishouLiveStatusPollInterval)
		select { case <-ctx.Done(): timer.Stop();return nil,ctx.Err();case <-timer.C: }
	}
	for {
		if err:=ctx.Err();err!=nil{return nil,err}
		credentials,err:=a.auth.LoadCredentials()
		if err!=nil{return nil,err}
		conn,err:=a.connectOnce(ctx,roomID,credentials.Cookie)
		if err==nil {
			a.mu.Lock()
			if ctx.Err()==nil { a.conn=conn }
			a.mu.Unlock()
			if ctx.Err()!=nil { _=conn.Close(websocket.StatusNormalClosure,"connection stopped");return nil,ctx.Err() }
			a.setLiveStatus("live")
			return conn,nil
		}
		if errors.Is(err,errKuaishouRoomOffline) { a.setLiveStatus("offline") } else { a.setLiveStatus("unknown") }
		timer:=time.NewTimer(kuaishouLiveStatusPollInterval)
		select { case <-ctx.Done(): timer.Stop();return nil,ctx.Err();case <-timer.C: }
	}
}

func (a *Adapter) readUntilClosed(ctx context.Context,conn *websocket.Conn,roomID string) error {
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
		messageType,data,err:=conn.Read(ctx)
		if err!=nil{cancel();<-heartbeatDone;return err}
		if messageType!=websocket.MessageBinary || len(data)==0 { continue }
		a.processSocketFrame(data,roomID)
	}
}

func (a *Adapter) connectOnce(ctx context.Context,roomID,cookie string)(*websocket.Conn,error) {
	info,err:=a.fetchRoomConnectionInfo(ctx,roomID,cookie)
	if err!=nil{return nil,err}
	a.mu.Lock(); a.ownerPlatformID = info.ownerPlatformID; a.mu.Unlock()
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


type kuaishouGiftInfo struct {
	name string
	imageURL string
}

func (a *Adapter) processSocketFrame(frame []byte,roomID string) {
	if a==nil || a.events==nil { return }
	events,err:=decodeKuaishouSocketFrame(frame,roomID)
	if err!=nil { return }
	a.mu.Lock(); ownerPlatformID := a.ownerPlatformID; a.mu.Unlock()
	for _,event:=range events {
		if isKuaishouRoomOwner(event.PlatformUserID, ownerPlatformID) { event.IsRoomOwner = true }
		if event.Type=="gift" {
			a.giftMu.RLock()
			info,ok:=a.giftCatalog[event.GiftID]
			a.giftMu.RUnlock()
			if ok {
				event.GiftName=info.name
				event.GiftImageURL=info.imageURL
				event.Content=fmt.Sprintf("赠送了 %s × %d",info.name,event.GiftCount)
			}
		}
		if event.Type=="danmaku" && a.mediaCatalog!=nil && event.Content!="" {
			for _,item:=range a.mediaCatalog.List("kuaishou","common",resource.TypeEmoticon) {
				if item.Name=="" || item.ImageURL=="" || !strings.Contains(event.Content,item.Name) { continue }
				event.Emoticons=append(event.Emoticons,eventstream.EmoticonToken{
					Text:item.Name, ResourceID:item.SourceID+":"+item.ID, URL:item.ImageURL,
					Width:item.Width, Height:item.Height,
				})
			}
		}
		a.events.Add(event)
	}
}

func (a *Adapter) refreshGiftCatalog(ctx context.Context,cookie,roomID string) {
	if a==nil { return }
	a.refreshGiftDirectory(ctx,cookie,roomID)
	a.refreshEmoticonDirectory(ctx,cookie,roomID)
}

func (a *Adapter) refreshGiftDirectory(ctx context.Context,cookie,roomID string) {
	requestCtx,cancel:=context.WithTimeout(ctx,8*time.Second); defer cancel()
	req,err:=http.NewRequestWithContext(requestCtx,http.MethodGet,"https://live.kuaishou.com/live_api/emoji/allgifts",nil); if err!=nil { return }
	setHeaders(req); req.Header.Set("Accept","application/json, text/plain, */*"); req.Header.Set("Referer","https://live.kuaishou.com/u/"+url.PathEscape(roomID))
	if cookie!="" { req.Header.Set("Cookie",cookie) }
	client:=*a.client; client.Timeout=8*time.Second
	resp,err:=client.Do(req); if err!=nil { return }; defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300 { return }
	var payload json.RawMessage; if err:=json.NewDecoder(io.LimitReader(resp.Body,4<<20)).Decode(&payload);err!=nil { return }
	items:=make(map[int]kuaishouGiftInfo)
	var walk func(json.RawMessage,string)
	walk=func(raw json.RawMessage,inheritedID string) {
		var list []json.RawMessage; if json.Unmarshal(raw,&list)==nil { for _,v:=range list { walk(v,"") }; return }
		var obj map[string]json.RawMessage; if json.Unmarshal(raw,&obj)!=nil { return }
		getString:=func(keys ...string) string { for _,k:=range keys { var s string; if len(obj[k])>0 { _=json.Unmarshal(obj[k],&s); if strings.TrimSpace(s)!="" { return strings.TrimSpace(s) } } }; return "" }
		getInt:=func(keys ...string) int { for _,k:=range keys { var n int; if len(obj[k])>0 { _=json.Unmarshal(obj[k],&n); if n>0 { return n } }; var s string; if len(obj[k])>0 { _=json.Unmarshal(obj[k],&s); if n,err:=strconv.Atoi(s);err==nil&&n>0{return n} } }; return 0 }
		id:=getInt("id","giftId","gift_id"); if id==0 { id,_=strconv.Atoi(inheritedID) }; name:=getString("name","giftName","gift_name"); image:=normalizeKuaishouGiftURL(getString("giftUrl","imageUrl","image_url","image","img"))
		if id>0 && name!="" { items[id]=kuaishouGiftInfo{name:name,imageURL:image} }
		for key,value:=range obj { walk(value,key) }
	}
	walk(payload,""); if len(items)==0 { return }
	a.giftMu.Lock(); a.giftCatalog=items; a.giftMu.Unlock()
	if a.mediaCatalog!=nil { for id,item:=range items { if item.imageURL=="" { continue }; a.mediaCatalog.Register(resource.Resource{PlatformID:"kuaishou",SourceID:roomID,Type:resource.TypeGift,ID:strconv.Itoa(id),Name:item.name,ImageURL:item.imageURL}) }; a.mediaCatalog.MarkRefreshed("kuaishou",roomID,resource.TypeGift,time.Now()) }
}

func (a *Adapter) refreshEmoticonDirectory(ctx context.Context,cookie,roomID string) {
	if a==nil || a.mediaCatalog==nil { return }
	requestCtx,cancel:=context.WithTimeout(ctx,8*time.Second)
	defer cancel()
	const endpoint="https://www.kuaishou.com/graphql"
	const query="query visionBaseEmoticons { visionBaseEmoticons { iconUrls } }"
	body,err:=json.Marshal(map[string]any{
		"operationName":"visionBaseEmoticons",
		"variables":map[string]any{},
		"query":query,
	})
	if err!=nil { return }
	req,err:=http.NewRequestWithContext(requestCtx,http.MethodPost,endpoint,bytes.NewReader(body))
	if err!=nil { return }
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("Accept","application/json, text/plain, */*")
	req.Header.Set("User-Agent",kuaishouUserAgent)
	req.Header.Set("Origin","https://www.kuaishou.com")
	req.Header.Set("Referer","https://www.kuaishou.com/new-reco")
	if cookie!="" { req.Header.Set("Cookie",cookie) }
	client:=*a.client
	client.Timeout=8*time.Second
	resp,err:=client.Do(req)
	if err!=nil { return }
	defer resp.Body.Close()
	if resp.StatusCode<200 || resp.StatusCode>=300 { return }
	if err:=registerKuaishouEmoticonDirectory(io.LimitReader(resp.Body,4<<20),a.mediaCatalog);err!=nil { return }
}

func registerKuaishouEmoticonDirectory(reader io.Reader,catalog *resource.Catalog) error {
	if catalog==nil { return errors.New("Kuaishou media catalog is unavailable") }
	var payload struct {
		Data struct {
			VisionBaseEmoticons struct { IconURLs map[string]string `json:"iconUrls"` } `json:"visionBaseEmoticons"`
			Data struct {
				VisionBaseEmoticons struct { IconURLs map[string]string `json:"iconUrls"` } `json:"visionBaseEmoticons"`
			} `json:"data"`
		} `json:"data"`
	}
	if err:=json.NewDecoder(reader).Decode(&payload);err!=nil { return err }
	iconURLs:=payload.Data.VisionBaseEmoticons.IconURLs
	if len(iconURLs)==0 { iconURLs=payload.Data.Data.VisionBaseEmoticons.IconURLs }
	if len(iconURLs)==0 { return errors.New("Kuaishou GraphQL response contains no visionBaseEmoticons.iconUrls") }
	tokens:=make([]string,0,len(iconURLs))
	for token:=range iconURLs { tokens=append(tokens,token) }
	sort.Strings(tokens)
	registered:=0
	for index,token:=range tokens {
		token=strings.TrimSpace(token)
		imageURL:=normalizeKuaishouGiftURL(iconURLs[token])
		if token=="" || imageURL=="" { continue }
		catalog.Register(resource.Resource{
			PlatformID:"kuaishou", SourceID:"common", Type:resource.TypeEmoticon,
			ID:token, Name:token, ImageURL:imageURL, SortOrder:index+1,
		})
		registered++
	}
	if registered==0 { return errors.New("Kuaishou GraphQL emoticon directory contains no usable image URLs") }
	catalog.MarkRefreshed("kuaishou","common",resource.TypeEmoticon,time.Now())
	return nil
}

func firstNonEmptyKuaishou(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" { return strings.TrimSpace(value) }
	}
	return ""
}

func normalizeKuaishouGiftURL(raw string) string {
	raw=strings.TrimSpace(raw)
	if strings.HasPrefix(raw,"//") { raw="https:"+raw }
	parsed,err:=url.Parse(raw)
	if err!=nil||parsed.Host==""||(parsed.Scheme!="http"&&parsed.Scheme!="https") { return "" }
	if parsed.Scheme=="http" { parsed.Scheme="https" }
	return parsed.String()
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
	state, decodeErr := decodeKuaishouRoomState(stateText)
	if decodeErr != nil { return roomConnectionInfo{}, fmt.Errorf("解析快手直播间状态失败：%w", decodeErr) }
	liveRoom,_:=state["liveroom"].(map[string]any)
	if liveRoom==nil{return roomConnectionInfo{},errors.New("快手直播间状态结构不完整")}
	playList,_:=liveRoom["playList"].([]any)
	var selected map[string]any
	for _,item:=range playList {
		room,_:=item.(map[string]any);if room==nil{continue}
		author,_:=room["author"].(map[string]any)
		if kuaishouAuthorID(author)==roomID && liveStreamID(room)!="" { selected=room;break }
		if selected==nil && liveStreamID(room)!="" { selected=room }
	}
	if selected==nil{return roomConnectionInfo{},errKuaishouRoomOffline}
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
	ownerPlatformID := kuaishouRoomOwnerID(selected, liveRoom)
	return roomConnectionInfo{
		roomID:roomID,ownerPlatformID:ownerPlatformID,liveStreamID:streamID,token:token,websocketURLs:urls,
		expTag:stringValue(stream["expTag"]),attach:stringValue(selected["expTag"]),
		pageID:generatePageID(),cookie:cookie,
	},nil
}

// decodeKuaishouRoomState preserves large numeric IDs exactly. The default
// encoding/json float64 representation rounds 17-19 digit user IDs, which can
// prevent the room owner from matching the corresponding live chat event.
func decodeKuaishouRoomState(data []byte) (map[string]any, error) {
	var state map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&state); err != nil { return nil, err }
	return state, nil
}

func kuaishouRoomOwnerID(selected, liveRoom map[string]any) string {
	for _, source := range []map[string]any{selected, liveRoom} {
		for _, key := range []string{"author", "authorInfo", "author_info", "owner", "user", "userInfo", "user_info"} {
			if identity, ok := source[key].(map[string]any); ok {
				if id := kuaishouAuthorID(identity); id != "" { return id }
			}
		}
	}
	return ""
}

func kuaishouAuthorID(author map[string]any) string {
	if author == nil { return "" }
	// The live page has returned the author identity both as a flat object
	// and nested under profile/user/userInfo depending on the page revision.
	for _, key := range []string{"principalId", "principal_id", "userId", "user_id", "userIdStr", "user_id_str", "uid", "id"} {
		if value := stringValue(author[key]); value != "" { return value }
	}
	for _, key := range []string{"user", "profile", "userInfo", "user_info", "authorInfo", "author_info"} {
		if nested, ok := author[key].(map[string]any); ok {
			if value := kuaishouAuthorID(nested); value != "" { return value }
		}
	}
	return ""
}

// isKuaishouRoomOwner compares the original platform IDs. Numeric conversion
// remains a fallback for older event fixtures, but the raw principalId is the
// authoritative identity and must not be hashed or rounded.
func isKuaishouRoomOwner(eventPlatformID, ownerPlatformID string) bool {
	eventPlatformID = strings.TrimSpace(eventPlatformID)
	ownerPlatformID = strings.TrimSpace(ownerPlatformID)
	if eventPlatformID == "" || ownerPlatformID == "" { return false }
	if eventPlatformID == ownerPlatformID { return true }
	eventID, eventErr := strconv.ParseUint(eventPlatformID, 10, 64)
	ownerID, ownerErr := strconv.ParseUint(ownerPlatformID, 10, 64)
	return eventErr == nil && ownerErr == nil && eventID == ownerID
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
