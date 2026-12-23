package huya

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestExtractHuyaIdentity(t *testing.T) {
	cookies:=[]*http.Cookie{
		{Name:"yyuid",Value:"123456"},
		{Name:"udb_n",Value:"Live%20User"},
		{Name:"udb_avatar",Value:"https://img.huya.com/avatar.png"},
	}
	uid,name,avatar:=extractHuyaIdentity(cookies)
	if uid!="123456"||name!="Live User"||avatar!="https://img.huya.com/avatar.png"{
		t.Fatalf("unexpected identity: %q %q %q",uid,name,avatar)
	}
}

func TestParseHuyaDomainURLs(t *testing.T) {
	var raw json.RawMessage=[]byte(`["https://www.huya.com/","https://m.huya.com/"]`)
	got:=parseHuyaDomainURLs(raw)
	if len(got)!=2||got[0]!="https://www.huya.com/"{t.Fatalf("unexpected URLs: %#v",got)}
}
