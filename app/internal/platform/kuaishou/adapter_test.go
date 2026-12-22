package kuaishou

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateWebsocketURL(t *testing.T) {
	if err:=validateWebsocketURL("wss://live-ws-pg-group3.kuaishou.com/websocket");err!=nil{t.Fatal(err)}
	for _,value:=range []string{
		"ws://live-ws-pg-group3.kuaishou.com/websocket",
		"wss://kuaishou.com.evil.example/websocket",
		"wss://user@live-ws.kuaishou.com/websocket",
		"https://live-ws.kuaishou.com/websocket",
	}{
		if err:=validateWebsocketURL(value);err==nil{t.Errorf("expected invalid WebSocket URL %q to be rejected",value)}
	}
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
