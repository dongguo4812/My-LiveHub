package huya

import (
	"encoding/json"
	"net/http"
	"strings"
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

func TestParseHuyaUserProfile(t *testing.T) {
	page := `<html><div class="video-list-info"><div class="podcast-box clearfix"><img src="//huyaimg.msstatic.com/avatar/test_180_135.jpg" alt=""><div class="podcast-info-intro"><h2>测试&amp;主播 <span>VIP</span></h2></div></div></div></html>`
	name,avatar:=parseHuyaUserProfile(page)
	if name!="测试&主播 VIP"{t.Fatalf("unexpected nickname: %q",name)}
	if avatar!="https://huyaimg.msstatic.com/avatar/test_180_135.jpg"{t.Fatalf("unexpected avatar: %q",avatar)}
}

func TestParseHuyaUserProfileMissingFields(t *testing.T) {
	name,avatar:=parseHuyaUserProfile("<html><body>not a profile</body></html>")
	if name!=""||avatar!=""{t.Fatalf("expected empty profile, got %q %q",name,avatar)}
}
