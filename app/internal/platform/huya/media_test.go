package huya

import (
	"encoding/binary"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
)

func TestHuyaEmoticonResourcesAreSelectableAndMapped(t *testing.T) {
	items := huyaEmoticonResources()
	if len(items) != 39 {
		t.Fatalf("emoticon resource count = %d, want 39", len(items))
	}
	catalog := resource.NewCatalog()
	for _, item := range items {
		catalog.Register(item)
	}
	tokens := extractHuyaEmoticons("hello /{dx and /{sh", catalog)
	if len(tokens) != 2 {
		t.Fatalf("emoticon token count = %d, want 2: %+v", len(tokens), tokens)
	}
	if tokens[0].Text != "/{dx" || tokens[0].URL == "" {
		t.Fatalf("first token was not mapped: %+v", tokens[0])
	}
}

func buildGiftListWUPResponse(t *testing.T, giftID int32, giftName, icon18, icon24, iconGIF, icon36 string) []byte {
	t.Helper()

	var identity tarsWriter
	identity.head(0, tarsStructBegin)
	identity.string(2, icon18)
	identity.string(3, icon24)
	identity.string(4, iconGIF)
	identity.string(17, icon36)
	identity.head(0, tarsStructEnd)

	var identities tarsWriter
	identities.head(16, tarsList)
	identities.int32(0, 1)
	identities.data = append(identities.data, identity.data...)

	var item tarsWriter
	item.head(0, tarsStructBegin)
	item.int32(1, giftID)
	item.string(2, giftName)
	item.int32(3, 100)
	item.data = append(item.data, identities.data...)
	item.head(0, tarsStructEnd)

	var list tarsWriter
	list.head(1, tarsList)
	list.int32(0, 1)
	list.data = append(list.data, item.data...)

	var response tarsWriter
	response.head(0, tarsStructBegin)
	response.data = append(response.data, list.data...)
	response.head(0, tarsStructEnd)

	var attrs tarsWriter
	attrs.stringBytesMap(0, map[string][]byte{"tRsp": response.data})
	var packet tarsWriter
	packet.int32(1, 3)
	packet.string(6, "getPropsList")
	packet.bytes(7, attrs.data)
	raw := make([]byte, 4+len(packet.data))
	binary.BigEndian.PutUint32(raw[:4], uint32(len(raw)))
	copy(raw[4:], packet.data)
	return raw
}

func TestHuyaGiftListResponseReadsPropsIdentityIcons(t *testing.T) {
	raw := buildGiftListWUPResponse(t, 20206, "荧光棒",
		"http://img.example/18.png&hash=old",
		"http://img.example/24.png&hash=old",
		"http://img.example/gift.gif&hash=old",
		"http://img.example/36.png&hash=old")

	items := parseHuyaGiftListResponse(raw)
	if len(items) != 1 {
		t.Fatalf("gift resource count = %d, want 1: %+v", len(items), items)
	}
	if items[0].ID != "20206" || items[0].Name != "荧光棒" {
		t.Fatalf("unexpected gift identity: %+v", items[0])
	}
	if items[0].ImageURL != "https://img.example/36.png" {
		t.Fatalf("gift icon = %q, want highest-priority normalized 36px URL", items[0].ImageURL)
	}
}

func TestHuyaGiftListResponseAcceptsBodyLengthPrefixAndTrailingBytes(t *testing.T) {
	raw := buildGiftListWUPResponse(t, 20208, "测试礼物", "", "http://img.example/24.png", "", "")
	// Some Huya responses report the WUP body length without the 4-byte prefix.
	binary.BigEndian.PutUint32(raw[:4], uint32(len(raw)-4))
	raw = append(raw, 0xde, 0xad, 0xbe, 0xef)

	items := parseHuyaGiftListResponse(raw)
	if len(items) != 1 || items[0].ID != "20208" || items[0].ImageURL != "https://img.example/24.png" {
		t.Fatalf("WUP body-length response was not parsed: %+v", items)
	}
}

func TestHuyaGiftListResponseFallsBackAcrossIconSizes(t *testing.T) {
	raw := buildGiftListWUPResponse(t, 20207, "小礼物",
		"http://img.example/18.png&hash=x",
		"//img.example/24.png&hash=x",
		"http://img.example/gift.gif&hash=x",
		"")

	items := parseHuyaGiftListResponse(raw)
	if len(items) != 1 || items[0].ImageURL != "https://img.example/24.png" {
		t.Fatalf("unexpected fallback gift icon: %+v", items)
	}
}

func TestBuildHuyaGetPropsListCommand(t *testing.T) {
	payload := buildHuyaGetPropsListCommand(12345)
	if len(payload) < 8 {
		t.Fatalf("getPropsList WUP request is unexpectedly short: %d", len(payload))
	}
	outer := tarsReader{data: payload}
	if command := outer.readInt32Tag(0, -1); command != 3 {
		t.Fatalf("WUP command = %d, want 3", command)
	}
	wup, err := outer.readBytesTag(1)
	if err != nil {
		t.Fatalf("WUP command payload is invalid: %v", err)
	}
	if len(wup) < 5 || int(binary.BigEndian.Uint32(wup[:4])) != len(wup) {
		t.Fatalf("invalid WUP packet framing")
	}
	packet := tarsReader{data: wup[4:]}
	if got := packet.readInt32Tag(1, -1); got != 3 {
		t.Fatalf("WUP version = %d, want 3", got)
	}
	if got := packet.readInt32Tag(2, -1); got != 0 {
		t.Fatalf("WUP packet type = %d, want normal request 0", got)
	}
	if got := packet.readInt32Tag(3, -1); got != 0 {
		t.Fatalf("WUP message type = %d, want 0", got)
	}
	if got := packet.readInt32Tag(4, -1); got != 0 {
		t.Fatalf("WUP request id = %d, want 0 (FocusLive protocol)", got)
	}
	if got := packet.readStringTag(5, ""); got != "PropsUIServer" {
		t.Fatalf("WUP servant = %q", got)
	}
	if got := packet.readStringTag(6, ""); got != "getPropsList" {
		t.Fatalf("WUP function = %q", got)
	}
	attributes, err := packet.readBytesTag(7)
	if err != nil {
		t.Fatalf("WUP request attributes are invalid: %v", err)
	}
	attributeReader := tarsReader{data: attributes}
	values, err := attributeReader.readStringBytesMapTag(0)
	if err != nil {
		t.Fatalf("WUP request map is invalid: %v", err)
	}
	request := tarsReader{data: values["tReq"]}
	outerHead, err := request.head()
	if err != nil || outerHead.tag != 0 || outerHead.typ != tarsStructBegin {
		t.Fatalf("getPropsList outer struct header = %#v, err=%v", outerHead, err)
	}
	nested, err := request.head()
	if err != nil || nested.tag != 1 || nested.typ != tarsStructBegin {
		t.Fatalf("getPropsList user id struct header = %#v, err=%v", nested, err)
	}
	if err := request.skip(tarsStructBegin); err != nil {
		t.Fatalf("getPropsList user id struct is invalid: %v", err)
	}
	if got := request.readStringTag(2, "missing"); got != "" {
		t.Fatalf("getPropsList sMd5 = %q, want empty", got)
	}
	if got := request.readInt32Tag(3, -1); got != 1 {
		t.Fatalf("getPropsList template type = %d, want TPL_MIRROR (1)", got)
	}
	if got := request.readStringTag(4, "missing"); got != "" {
		t.Fatalf("getPropsList version = %q, want empty", got)
	}
	if got := request.readInt32Tag(5, -1); got != 0 {
		t.Fatalf("getPropsList app id = %d, want 0", got)
	}
	if got := request.readInt32Tag(6, -1); got != 0 {
		t.Fatalf("getPropsList presenter uid = %d, want 0", got)
	}
	if got := request.readInt32Tag(7, -1); got != 0 {
		t.Fatalf("getPropsList sid = %d, want 0", got)
	}
	if got := request.readInt32Tag(8, -1); got != 0 {
		t.Fatalf("getPropsList sub sid = %d, want 0", got)
	}
	if end, err := request.head(); err != nil || end.tag != 0 || end.typ != tarsStructEnd {
		t.Fatalf("getPropsList outer struct terminator = %#v, err=%v", end, err)
	}
}
