package huya

import (
	"encoding/binary"
	"net/http"
	"testing"
)

func TestExtractHuyaIdentity(t *testing.T) {
	cookies := []*http.Cookie{
		{Name: "yyuid", Value: "123456"},
		{Name: "udb_n", Value: "Live%20User"},
		{Name: "udb_avatar", Value: "https://img.huya.com/avatar.png"},
	}
	uid, name, avatar := extractHuyaIdentity(cookies)
	if uid != "123456" || name != "Live User" || avatar != "https://img.huya.com/avatar.png" {
		t.Fatalf("unexpected identity: %q %q %q", uid, name, avatar)
	}
}

func TestParseHuyaDomainURLs(t *testing.T) {
	raw := []byte(`["https://www.huya.com/","https://m.huya.com/"]`)
	got := parseHuyaDomainURLs(raw)
	if len(got) != 2 || got[0] != "https://www.huya.com/" {
		t.Fatalf("unexpected URLs: %#v", got)
	}
}

func TestHuyaLoginUID(t *testing.T) {
	if got := huyaLoginUID("yyuid=123; udb_uid=456; guid=abc", "123"); got != 456 {
		t.Fatalf("udb_uid should take precedence, got %d", got)
	}
	if got := huyaLoginUID("yyuid=123; guid=abc", ""); got != 123 {
		t.Fatalf("yyuid fallback failed, got %d", got)
	}
}

func TestBuildHuyaUserProfileRequest(t *testing.T) {
	raw := buildHuyaUserProfileRequest(456, "test-guid", "yyuid=123; guid=test-guid")
	if len(raw) < 5 || int(binary.BigEndian.Uint32(raw[:4])) != len(raw) {
		t.Fatal("invalid TUP3 packet length prefix")
	}
	packet := tarsReader{data: raw[4:]}
	if got := packet.readInt32Tag(1, -1); got != 3 {
		t.Fatalf("packet version=%d", got)
	}
	if got := packet.readStringTag(5, ""); got != "huyauserui" {
		t.Fatalf("servant=%q", got)
	}
	if got := packet.readStringTag(6, ""); got != "getUserProfile" {
		t.Fatalf("method=%q", got)
	}
	buffer, err := packet.readBytesTag(7)
	if err != nil {
		t.Fatal(err)
	}
	values, err := readTarsStringBytesMap(buffer, 0)
	if err != nil {
		t.Fatal(err)
	}
	request, ok := values["tReq"]
	if !ok {
		t.Fatal("missing tReq")
	}
	req := tarsReader{data: request}
	if err := req.structBegin(0); err != nil {
		t.Fatal(err)
	}
	if err := req.structBegin(0); err != nil {
		t.Fatal(err)
	}
	if got := req.readInt64Tag(0, 0); got != 456 {
		t.Fatalf("HuyaUserId.lUid=%d", got)
	}
	if got := req.readStringTag(1, ""); got != "test-guid" {
		t.Fatalf("guid=%q", got)
	}
	if got := req.readStringTag(3, ""); got != huyaUserProfileUA {
		t.Fatalf("user agent=%q", got)
	}
	if got := req.readStringTag(4, ""); got != "yyuid=123;guid=test-guid" {
		t.Fatalf("cookie=%q", got)
	}
	if got := req.readInt32Tag(5, -1); got != 0 {
		t.Fatalf("token type=%d", got)
	}
	_ = req.readStringTag(6, "")
	_ = req.readStringTag(7, "")
	// Consume the nested HuyaUserId end marker before reading the enclosing
	// GetUserProfileReq field with tag 1.
	end, err := req.head()
	if err != nil || end.typ != tarsStructEnd || end.tag != 0 {
		t.Fatalf("nested HuyaUserId end marker = %#v, err=%v", end, err)
	}
	if got := req.readInt64Tag(1, 0); got != 456 {
		t.Fatalf("target UID=%d", got)
	}
}

func TestDecodeHuyaUserProfileResponse(t *testing.T) {
	var userBase tarsWriter
	userBase.head(0, tarsStructBegin)
	userBase.int64(0, 456)
	userBase.string(1, "虎牙昵称")
	userBase.string(2, "http://huyaimg.msstatic.com/avatar/test.jpg")
	userBase.head(0, tarsStructEnd)

	var profile tarsWriter
	profile.head(0, tarsStructBegin)
	profile.data = append(profile.data, userBase.data...)
	profile.head(0, tarsStructEnd)

	var response tarsWriter
	response.head(0, tarsStructBegin)
	response.data = append(response.data, profile.data...)
	response.head(0, tarsStructEnd)

	var tupData tarsWriter
	tupData.stringBytesMap(0, map[string][]byte{"tRsp": response.data})

	var packet tarsWriter
	packet.int32(1, 3)
	packet.int32(2, 0)
	packet.int32(3, 0)
	packet.int32(4, 1)
	packet.string(5, "huyauserui")
	packet.string(6, "getUserProfile")
	packet.bytes(7, tupData.data)
	packet.int32(8, 5000)
	packet.stringStringMap(9, map[string]string{})
	packet.stringStringMap(10, map[string]string{})

	raw := make([]byte, 4+len(packet.data))
	binary.BigEndian.PutUint32(raw[:4], uint32(len(raw)))
	copy(raw[4:], packet.data)

	name, avatar, err := decodeHuyaUserProfileResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if name != "虎牙昵称" {
		t.Fatalf("nickname=%q", name)
	}
	if avatar != "https://huyaimg.msstatic.com/avatar/test.jpg" {
		t.Fatalf("avatar=%q", avatar)
	}
}

func TestDecodeHuyaUserProfileResponseRejectsInvalidPacket(t *testing.T) {
	if _, _, err := decodeHuyaUserProfileResponse([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected invalid packet error")
	}
}
