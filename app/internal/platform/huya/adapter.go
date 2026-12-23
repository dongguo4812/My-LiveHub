package huya

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
)

const (
	huyaRoomProfileURL="https://mp.huya.com/cache.php?m=Live&do=profileRoom&roomid=%s&showSecret=1"
	huyaDanmakuWS="wss://wsapi.huya.com"
	huyaReadLimit=32<<20
)

type Adapter struct{
	auth *AuthManager
	client *http.Client
	events *eventstream.Buffer
	mu sync.Mutex
	roomID string
	conn *websocket.Conn
	cancel context.CancelFunc
	done chan struct{}
	failureHandler func(error)
	liveStatusHandler func()
	liveStatus string
	ownerUID int64
		mediaCatalog *resource.Catalog
}

type roomProfile struct{
	Status int `json:"status"`
	Data struct{
		RealLiveStatus string `json:"realLiveStatus"`
		LiveStatus string `json:"liveStatus"`
		LiveData struct{UID flexInt `json:"uid"`;Channel flexInt `json:"channel"`} `json:"liveData"`
		ProfileInfo struct{UID flexInt `json:"uid"`;YYID flexInt `json:"yyid"`} `json:"profileInfo"`
		Stream *struct{Base []struct{ChannelID flexInt `json:"lChannelId"`} `json:"baseSteamInfoList"`} `json:"stream"`
	} `json:"data"`
}
type flexInt int64
func(f *flexInt)UnmarshalJSON(data []byte)error{
	s:=strings.Trim(strings.TrimSpace(string(data)),`"`);if s==""||s=="null"{*f=0;return nil}
	if n,e:=strconv.ParseInt(s,10,64);e==nil{*f=flexInt(n);return nil}
	if n,e:=strconv.ParseFloat(s,64);e==nil{*f=flexInt(int64(n));return nil}
	return fmt.Errorf("虎牙返回无效数字 %q",s)
}

func NewAdapter(auth *AuthManager,roomID string,events *eventstream.Buffer)(*Adapter,error){
	if auth==nil{return nil,errors.New("虎牙登录管理器不能为空")}
	if events==nil{return nil,errors.New("共享直播事件队列不能为空")}
	normalized,err:=normalizeAdapterRoomID(roomID);if err!=nil{return nil,err}
	return &Adapter{auth:auth,client:&http.Client{Timeout:15*time.Second},events:events,roomID:normalized,liveStatus:"unknown"},nil
}
func normalizeAdapterRoomID(roomID string)(string,error){
	roomID=strings.TrimSpace(roomID);if roomID==""{return "",nil}
	for _,r:=range roomID{if r<'0'||r>'9'{return "",errors.New("虎牙房间号只能填写数字")}}
	return roomID,nil
}

 // ResolveFanMedal uses the decoration embedded in a live message notice.
 // It trusts that decoration only while connected to the same room whose
 // broadcaster UID was resolved from the room profile.
func (a *Adapter) ResolveFanMedal(ctx context.Context, event eventstream.Event) (platform.FanMedalEvidence, error) {
	if a == nil { return platform.FanMedalEvidence{}, errors.New("虎牙粉丝牌验证器不可用") }
	if event.PlatformID != "huya" || event.Source != "live" || event.Type != "danmaku" {
		return platform.FanMedalEvidence{}, errors.New("事件不是当前虎牙直播弹幕")
	}
	a.mu.Lock()
	roomID, ownerUID, connected := a.roomID, a.ownerUID, a.cancel != nil
	a.mu.Unlock()
	roomNumber, err := strconv.Atoi(roomID)
	if err != nil || roomNumber <= 0 || event.RoomID != roomNumber {
		return platform.FanMedalEvidence{}, errors.New("虎牙事件不属于当前连接房间")
	}
	if !connected || ownerUID <= 0 {
		return platform.FanMedalEvidence{}, errors.New("无法确认当前虎牙房间主播身份")
	}
	userID := strings.TrimSpace(event.PlatformUserID)
	if userID == "" || event.FanMedalLevel < 1 || strings.TrimSpace(event.FanMedalName) == "" {
		return platform.FanMedalEvidence{}, nil
	}
	return platform.FanMedalEvidence{
		PlatformID: "huya", RoomID: roomNumber, UserID: userID,
		OwnerID: strconv.FormatInt(ownerUID, 10), Present: true, Verified: true,
		Level: event.FanMedalLevel, Name: event.FanMedalName,
	}, nil
}

func(a *Adapter)ID()string{return "huya"}
func(a *Adapter)DisplayName()string{return "虎牙"}
func(a *Adapter)RoomIdentifier()string{return a.RoomID()}
func(a *Adapter)Capabilities()platform.PlatformCapabilities{return platform.PlatformCapabilities{SimulatorEvents:[]platform.SimulatorEventCapability{{Type:"danmaku",Label:"弹幕"},{Type:"gift",Label:"礼物"},{Type:"guard",Label:"开通守护"},{Type:"follow",Label:"关注"},{Type:"like",Label:"点赞"},{Type:"welcome",Label:"欢迎进场"},{Type:"share",Label:"分享直播间"}}}}
func(a *Adapter)RoomID()string{a.mu.Lock();defer a.mu.Unlock();return a.roomID}
func(a *Adapter)SetRoomID(value string)error{
	if a==nil{return errors.New("虎牙连接适配器不可用")}
	roomID,err:=normalizeAdapterRoomID(value);if err!=nil{return err}
	a.mu.Lock();defer a.mu.Unlock();if a.cancel!=nil{return errors.New("虎牙连接期间不能修改房间号")};a.roomID=roomID;return nil
}
func(a *Adapter)SetConnectionFailureHandler(handler func(error)){a.mu.Lock();a.failureHandler=handler;a.mu.Unlock()}
func(a *Adapter)SetLiveStatusChangeHandler(handler func()){a.mu.Lock();a.liveStatusHandler=handler;a.mu.Unlock()}
func(a *Adapter)setLiveStatus(status string){a.mu.Lock();changed:=a.liveStatus!=status;a.liveStatus=status;handler:=a.liveStatusHandler;a.mu.Unlock();if changed&&handler!=nil{handler()}}
func(a *Adapter)LiveStatus()string{a.mu.Lock();defer a.mu.Unlock();return a.liveStatus}
func(a *Adapter)setFailure(err error){a.mu.Lock();handler:=a.failureHandler;a.mu.Unlock();if handler!=nil{handler(err)}}

func(a *Adapter)Connect(ctx context.Context)error{
	if a==nil||a.auth==nil{return errors.New("虎牙连接适配器不可用")}
	a.mu.Lock();if a.cancel!=nil{a.mu.Unlock();return nil};roomID:=a.roomID;a.mu.Unlock()
	if roomID==""{return errors.New("请先填写虎牙直播间房间号")}
	credentials,err:=a.auth.LoadCredentials();if err!=nil{return fmt.Errorf("读取虎牙登录凭据失败：%w",err)}
	profile,err:=a.fetchRoomProfile(ctx,roomID,credentials.Cookie);if err!=nil{return err}
	// FocusLive 使用 profileInfo.uid 作为命令 16 的房间分组 UID，
	// 同一个 UID 也用于 getPropsList 请求；不能用直播流 channelID 替代。
	roomUID:=int64(profile.Data.ProfileInfo.UID)
	if roomUID==0{roomUID=int64(profile.Data.LiveData.UID)}
	if roomUID==0{roomUID=int64(profile.Data.ProfileInfo.YYID)}
	if roomUID==0{return errors.New("无法从虎牙房间资料中解析主播 UID")}
	headers:=http.Header{"User-Agent":[]string{huyaUserAgent},"Origin":[]string{"https://www.huya.com"},"Referer":[]string{"https://www.huya.com/"+roomID},"Cookie":[]string{credentials.Cookie}}
	dialCtx,cancelDial:=context.WithTimeout(ctx,12*time.Second)
	conn,_,err:=websocket.Dial(dialCtx,huyaDanmakuWS,&websocket.DialOptions{HTTPHeader:headers})
	cancelDial();if err!=nil{return fmt.Errorf("连接虎牙弹幕服务器失败：%w",err)}
	conn.SetReadLimit(huyaReadLimit)
	if err:=conn.Write(ctx,websocket.MessageBinary,buildHuyaRegisterPayload(roomUID));err!=nil{_ = conn.Close(websocket.StatusInternalError,"register failed");return fmt.Errorf("发送虎牙弹幕注册包失败：%w",err)}
	// 礼物目录请求复用已注册的主连接，避免同一主播 UID 的第二个
	// RegisterGroup 会话干扰真实直播间的弹幕订阅。
	if request := buildHuyaGetPropsListCommand(roomUID); len(request) > 0 {
		// 目录请求失败不单独改变直播间连接状态；主 readLoop 负责判断连接是否断开。
		_ = conn.Write(ctx, websocket.MessageBinary, request)
	}
	runCtx,cancel:=context.WithCancel(context.Background());done:=make(chan struct{})
	a.mu.Lock();if a.cancel!=nil{a.mu.Unlock();cancel();_ = conn.Close(websocket.StatusNormalClosure,"duplicate");return nil};a.conn=conn;a.cancel=cancel;a.done=done;a.ownerUID=roomUID;a.mu.Unlock()
	a.setLiveStatus(resolveHuyaLiveStatus(profile))
	go a.readLoop(runCtx,conn,roomID,done)
	go a.watchLiveStatus(runCtx,roomID,credentials.Cookie)
	return nil
}

func resolveHuyaLiveStatus(profile roomProfile) string {
	for _, raw := range []string{profile.Data.RealLiveStatus, profile.Data.LiveStatus} {
		switch strings.ToUpper(strings.TrimSpace(raw)) {
		case "ON", "LIVE", "1":
			return "live"
		case "OFF", "OFFLINE", "0":
			return "offline"
		}
	}
	if profile.Data.Stream != nil && len(profile.Data.Stream.Base) > 0 {
		return "live"
	}
	return "offline"
}

// watchLiveStatus refreshes the room's broadcast state independently from the
// danmaku WebSocket. A transient profile API failure keeps the last known state.
func (a *Adapter) watchLiveStatus(ctx context.Context, roomID, cookie string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			requestCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			profile, err := a.fetchRoomProfile(requestCtx, roomID, cookie)
			cancel()
			if err == nil {
				a.setLiveStatus(resolveHuyaLiveStatus(profile))
			}
		}
	}
}
func(a *Adapter)Disconnect(ctx context.Context)error{
	if a==nil{return nil}
	a.mu.Lock();cancel,conn,done:=a.cancel,a.conn,a.done;a.cancel=nil;a.conn=nil;a.done=nil;a.liveStatus="unknown";a.mu.Unlock()
	if cancel==nil{return nil};cancel();if conn!=nil{_ = conn.Close(websocket.StatusNormalClosure,"user disconnected")}
	if done!=nil{select{case<-done:case<-ctx.Done():return ctx.Err()}}
	return nil
}
func(a *Adapter)fetchRoomProfile(ctx context.Context,roomID,cookie string)(roomProfile,error){
	endpoint:=fmt.Sprintf(huyaRoomProfileURL,url.QueryEscape(roomID));req,err:=http.NewRequestWithContext(ctx,http.MethodGet,endpoint,nil);if err!=nil{return roomProfile{},err}
	req.Header.Set("User-Agent","Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:123.0) Gecko/20100101 Firefox/123.0");req.Header.Set("Referer","https://www.huya.com/");req.Header.Set("Origin","https://www.huya.com");req.Header.Set("Accept","*/*");if cookie!=""{req.Header.Set("Cookie",cookie)}
	resp,err:=a.client.Do(req);if err!=nil{return roomProfile{},fmt.Errorf("读取虎牙直播间资料失败：%w",err)};defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return roomProfile{},fmt.Errorf("虎牙房间资料接口返回 HTTP %d",resp.StatusCode)}
	var profile roomProfile;if err:=json.NewDecoder(resp.Body).Decode(&profile);err!=nil{return roomProfile{},fmt.Errorf("解析虎牙房间资料失败：%w",err)}
	if profile.Status!=200{return roomProfile{},fmt.Errorf("虎牙房间资料返回 status=%d，房间号可能无效",profile.Status)}
	return profile,nil
}
func buildHuyaRegisterPayload(roomUID int64)[]byte{
	topics:=[]string{"live:"+strconv.FormatInt(roomUID,10),"chat:"+strconv.FormatInt(roomUID,10)}
	var oos tarsWriter;oos.stringList(0,topics);oos.string(1,"")
	var command tarsWriter;command.int32(0,16);command.bytes(1,oos.data);return command.data
}
func(a *Adapter)readLoop(ctx context.Context,conn *websocket.Conn,roomID string,done chan struct{}){
	defer close(done)
	defer func(){
		a.mu.Lock()
		var cancel context.CancelFunc
		if a.done==done{cancel=a.cancel;a.cancel=nil;a.conn=nil;a.done=nil}
		a.mu.Unlock()
		if cancel!=nil{cancel()}
		a.setLiveStatus("unknown")
	}()

	hbCtx,stop:=context.WithCancel(ctx)
	hbDone:=make(chan struct{})
	go func(){
		defer close(hbDone)
		ticker:=time.NewTicker(20*time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				if err:=conn.Write(hbCtx,websocket.MessageBinary,huyaHeartbeat);err!=nil{
					_ = conn.Close(websocket.StatusGoingAway,"heartbeat failed")
					return
				}
			}
		}
	}()

	for {
		_,data,err:=conn.Read(ctx)
		if err!=nil{
			stop()
			<-hbDone
			if ctx.Err()==nil{a.setFailure(fmt.Errorf("虎牙弹幕连接中断：%w",err))}
			return
		}
		a.handleFrame(roomID,data)
	}
}
func(a *Adapter)handleFrame(roomID string,data []byte){
	outer:=tarsReader{data:data}
	command:=outer.readInt32Tag(0,-1)
	innerBytes,err:=outer.readBytesTag(1)
	if err!=nil{return}
	switch command {
	case 4:
		a.cacheGiftResources(roomID,parseHuyaGiftListResponse(innerBytes))
	case 7:
		inner:=tarsReader{data:innerBytes}
		uri:=inner.readInt32Tag(1,-1)
		payload,err:=inner.readBytesTag(2)
		if err==nil{a.handlePushMessage(roomID,uri,payload)}
	case 22:
		// EWSCmdS2C_MsgPushReq_V2：一帧中可包含多个 URI 消息。
		push:=tarsReader{data:innerBytes}
		items,err:=push.readStructListTag(1)
		if err!=nil{return}
		for _,item:=range items{
			uri:=item.readInt32Tag(0,-1)
			payload,err:=item.readBytesTag(1)
			if err==nil{a.handlePushMessage(roomID,uri,payload)}
		}
	}
}

func(a *Adapter)handlePushMessage(roomID string,uri int32,payloadBytes []byte){
	payload:=tarsReader{data:payloadBytes}
	roomNumber,_:=strconv.Atoi(roomID)
	switch uri {
	case 1400:
		// userInfo (tag 0) is a nested struct. Read it independently so its
		// STRUCT_END marker cannot block access to the outer content (tag 3).
		userInfo, err := payload.readStructTag(0)
		if err != nil {
			return
		}
		uid := userInfo.readInt64Tag(0, 0)
		nickname := userInfo.readStringTag(2, "匿名")
		content := payload.readStringTag(3, "")
		if strings.TrimSpace(content) == "" {
			return
		}
		color := uint32(0xffffff)
		if bulletFormat, err := payload.readStructTag(6); err == nil {
			color = uint32(bulletFormat.readInt32Tag(0, int32(color)))
		}
		fanMedalName, fanMedalLevel := parseHuyaFanMedal(&payload)
		a.mu.Lock()
		ownerUID := a.ownerUID
		a.mu.Unlock()
		// The room profile UID is the authoritative broadcaster identity.
		// Preserve the int64 comparison so large Huya UIDs are never rounded.
		isRoomOwner := uid > 0 && ownerUID > 0 && uid == ownerUID
		a.events.Add(eventstream.Event{
			PlatformID: "huya", Source: "live", Type: "danmaku", RoomID: roomNumber,
			UserID: int(uid), PlatformUserID: strconv.FormatInt(uid, 10), UserName: nickname,
			IsRoomOwner: isRoomOwner, FanMedalName: fanMedalName, FanMedalLevel: fanMedalLevel,
			Content: content, Emoticons: extractHuyaEmoticons(content, a.getMediaCatalog()),
			Timestamp: time.Now().UnixMilli(), Color: color,
		})
	case 6501:
		itemID:=payload.readInt32Tag(0,0)
		count:=payload.readInt32Tag(2,0)
		presenterUID:=payload.readInt64Tag(3,0)
		senderUID:=payload.readInt64Tag(4,0)
		_ = payload.readStringTag(5,"")
		senderName:=payload.readStringTag(6,"匿名")
		sendContent:=payload.readStringTag(7,"");giftNameFromPacket:=payload.readStringTag(20,"")
		a.mu.Lock();ownerUID:=a.ownerUID;a.mu.Unlock()
		if itemID<=0||count<=0||presenterUID==0||ownerUID==0||presenterUID!=ownerUID{return}
		giftName:=strings.TrimSpace(giftNameFromPacket);if giftName==""{giftName=strings.TrimSpace(sendContent)}
		if giftName==""{giftName=fmt.Sprintf("虎牙礼物 #%d",itemID)}
		giftImageURL,giftAnimationURL:="","";if catalog:=a.getMediaCatalog();catalog!=nil{if item,ok:=catalog.Find("huya",roomID,resource.TypeGift,strconv.Itoa(int(itemID)));ok{giftName=firstHuyaNonEmpty(giftName,item.Name);giftImageURL=item.ImageURL;giftAnimationURL=item.AnimationURL}}
		a.events.Add(eventstream.Event{PlatformID:"huya",Source:"live",Type:"gift",RoomID:roomNumber,UserID:int(senderUID),PlatformUserID:strconv.FormatInt(senderUID,10),UserName:senderName,GiftID:int(itemID),GiftResourceID:strconv.Itoa(int(itemID)),GiftName:giftName,GiftCount:int(count),GiftImageURL:giftImageURL,GiftAnimationURL:giftAnimationURL,Content:fmt.Sprintf("赠送了 %s × %d",giftName,count),Timestamp:time.Now().UnixMilli()})
	}
}

func (a *Adapter) getMediaCatalog() *resource.Catalog {
	if a == nil { return nil }
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mediaCatalog
}

func(a *Adapter)SetMediaCatalog(c *resource.Catalog){
	if a==nil{return}
	a.mu.Lock()
	a.mediaCatalog=c
	a.mu.Unlock()
	if c!=nil{
		c.SetPlatformScopeDirectory(a.ID(),"rooms")
		for _,item:=range huyaEmoticonResources(){c.Register(item)}
	}
}

var _ platform.FanMedalProvider=(*Adapter)(nil)
var _ platform.Adapter=(*Adapter)(nil)
var _ platform.PlatformInfoProvider=(*Adapter)(nil)
var _ platform.CapabilitiesProvider=(*Adapter)(nil)
var _ platform.ConnectionFailureReporter=(*Adapter)(nil)
var _ platform.LiveStatusProvider=(*Adapter)(nil)
var _ platform.LiveStatusChangeReporter=(*Adapter)(nil)
