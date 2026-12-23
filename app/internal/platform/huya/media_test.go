package huya

import (
	"encoding/binary"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
)

func TestHuyaEmoticonResourcesAreSelectableAndMapped(t *testing.T) {
	items := huyaEmoticonResources()
	if len(items) != 39 { t.Fatalf("emoticon resource count = %d, want 39", len(items)) }
	catalog := resource.NewCatalog()
	for _, item := range items { catalog.Register(item) }
	tokens := extractHuyaEmoticons("hello /{dx and /{sh", catalog)
	if len(tokens) != 2 { t.Fatalf("emoticon token count = %d, want 2: %+v", len(tokens), tokens) }
	if tokens[0].Text != "/{dx" || tokens[0].URL == "" { t.Fatalf("first token was not mapped: %+v", tokens[0]) }
}

func TestHuyaGiftListResponseReadsIconFields(t *testing.T) {
	var item tarsWriter
	item.head(0, tarsStructBegin); item.int32(1, 20206); item.string(2, "荧光棒"); item.int32(3, 100)
	item.string(28, "http://huyaimg.msstatic.com/cdnimage/actprop/20206.png"); item.head(0, tarsStructEnd)
	var response tarsWriter
	response.head(1, tarsList); response.int32(0, 1); response.data = append(response.data, item.data...)
	var attrs tarsWriter
	attrs.stringBytesMap(0, map[string][]byte{"tRsp": response.data})
	var packet tarsWriter
	packet.int32(1, 3); packet.string(6, "getPropsList"); packet.bytes(7, attrs.data)
	raw := make([]byte, 4+len(packet.data)); binary.BigEndian.PutUint32(raw[:4], uint32(len(raw))); copy(raw[4:], packet.data)
	items := parseHuyaGiftListResponse(raw)
	if len(items) != 1 || items[0].ID != "20206" || items[0].Name != "荧光棒" || items[0].ImageURL != "https://huyaimg.msstatic.com/cdnimage/actprop/20206.png" {
		t.Fatalf("unexpected Huya gift resource: %+v", items)
	}
}

func TestBuildHuyaGetPropsListCommand(t *testing.T) {
	payload := buildHuyaGetPropsListCommand(12345)
	if len(payload) < 8 { t.Fatalf("getPropsList WUP request is unexpectedly short: %d", len(payload)) }
	outer := tarsReader{data:payload}
	if command := outer.readInt32Tag(0, -1); command != 3 { t.Fatalf("WUP command = %d, want 3", command) }
	wup, err := outer.readBytesTag(1)
	if err != nil { t.Fatalf("WUP command payload is invalid: %v", err) }
	if len(wup) < 5 || int(binary.BigEndian.Uint32(wup[:4])) != len(wup) { t.Fatalf("invalid WUP packet framing") }
	packet := tarsReader{data: wup[4:]}
	if got := packet.readInt32Tag(1, -1); got != 3 { t.Fatalf("WUP version = %d, want 3", got) }
	if got := packet.readInt32Tag(2, -1); got != 0 { t.Fatalf("WUP packet type = %d, want normal request 0", got) }
	if got := packet.readInt32Tag(3, -1); got != 0 { t.Fatalf("WUP message type = %d, want 0", got) }
	if got := packet.readStringTag(5, ""); got != "PropsUIServer" { t.Fatalf("WUP servant = %q", got) }
	if got := packet.readStringTag(6, ""); got != "getPropsList" { t.Fatalf("WUP function = %q", got) }
	if got := packet.readInt32Tag(8, -1); got != 5000 { t.Fatalf("WUP timeout = %d, want 5000", got) }
}
