package kuaishou

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateWebsocketURL(t *testing.T) {
	for _,value:=range []string{
		"wss://live-ws-pg-group3.kuaishou.com/websocket",
		"wss://livejs-ws-group8.gifshow.com/websocket",
		"wss://livejs-ws.kuaishou.cn/websocket",
	}{
		if err:=validateWebsocketURL(value);err!=nil{t.Errorf("expected official endpoint %q to be accepted: %v",value,err)}
	}
	for _,value:=range []string{
		"ws://live-ws-pg-group3.kuaishou.com/websocket",
		"wss://kuaishou.com.evil.example/websocket",
		"wss://user@live-ws.kuaishou.com/websocket",
		"https://live-ws.kuaishou.com/websocket",
	}{
		if err:=validateWebsocketURL(value);err==nil{t.Errorf("expected invalid WebSocket URL %q to be rejected",value)}
	}
}


func TestExpandWebsocketEndpointsFromLegacyGroupAddress(t *testing.T) {
	got:=expandWebsocketEndpoints([]string{"https://livejs.kuaishou.com/group8"})
	want:=[]string{
		"wss://livejs-ws-group8.gifshow.com/websocket",
		"wss://livejs-ws.kuaishou.cn/websocket",
		"wss://livejs.kuaishou.com/group8",
	}
	if len(got)!=len(want){t.Fatalf("got %#v, want %#v",got,want)}
	for i:=range want{if got[i]!=want[i]{t.Fatalf("endpoint[%d]=%q, want %q",i,got[i],want[i])}}
}

func TestResolveKwwUsesCookieFingerprint(t *testing.T) {
	got:=resolveKww("did=device; kwfv1=abc%2Fdef")
	if got!="abc/def###ssrc"{t.Fatalf("got %q",got)}
}

func TestGenerateKwwProducesEncryptedServerSignature(t *testing.T) {
	got:=generateKww()
	if !strings.HasSuffix(got,"###ssrd"){t.Fatalf("unexpected signature suffix: %q",got)}
	raw,err:=base64.StdEncoding.DecodeString(strings.TrimSuffix(got,"###ssrd"))
	if err!=nil{t.Fatal(err)}
	if len(raw)==0||len(raw)%16!=0{t.Fatalf("AES-CBC payload length is invalid: %d",len(raw))}
}

func TestGeneratePageIDMatchesKuaishouWebClientFormat(t *testing.T) {
	const alphabet = "useandom-26T198340PX75pxJACKVERYMINDBUSHWOLF_GQZbfghjklqvwyzrict"
	id := generatePageID()
	if len(id) != 16 { t.Fatalf("page ID length = %d, want 16", len(id)) }
	for _, value := range id {
		if !strings.ContainsRune(alphabet, value) { t.Fatalf("page ID contains unexpected character %q", value) }
	}
}


func TestLiveStatusProviderNotifiesOnlyWhenStatusChanges(t *testing.T) {
	adapter := &Adapter{}
	if got := adapter.LiveStatus(); got != "unknown" {
		t.Fatalf("initial live status = %q, want unknown", got)
	}
	notifications := 0
	adapter.SetLiveStatusChangeHandler(func() { notifications++ })
	adapter.setLiveStatus("offline")
	adapter.setLiveStatus("offline")
	adapter.setLiveStatus("live")
	if got := adapter.LiveStatus(); got != "live" {
		t.Fatalf("live status = %q, want live", got)
	}
	if notifications != 2 {
		t.Fatalf("status notifications = %d, want 2", notifications)
	}
}
