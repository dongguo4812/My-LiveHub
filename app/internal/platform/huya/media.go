package huya

import (
	"encoding/binary"
	"net/url"
	"strconv"
	"strings"
	"time"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
)

type huyaEmoticonDefinition struct { name, code string }

var huyaEmoticonDefinitions = []huyaEmoticonDefinition{
	{"大笑","dx"},{"送花","sh"},{"偷笑","tx"},{"大哭","dk"},{"嘿哈","hh"},{"666","66"},{"感动","gd"},{"疑问","yw"},{"喜欢","xh"},{"奸笑","jx"},{"赞","zan"},{"可爱","ka"},{"傲慢","am"},{"开心","kx"},{"拜拜","88"},{"害羞","hx"},{"衰","zs"},{"吐血","pu"},{"嘴馋","zc"},{"生气","sq"},{"扶额","fe"},{"闭嘴","bz"},{"枯萎","kw"},{"嘘","xu"},{"笑哭","xk"},{"流汗","lh"},{"不看","bk"},{"哈欠","hq"},{"调皮","tp"},{"鬼脸","gl"},{"戳脸","cl"},{"大哥","dg"},{"困","kun"},{"拥抱","yb"},{"猪头","zt"},{"骷髅","kl"},{"臭臭","cc"},{"心动","xd"},{"刀","dao"},
}

func normalizeHuyaResourceURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if amp := strings.IndexByte(raw, '&'); amp >= 0 { raw = raw[:amp] }
	if strings.HasPrefix(raw, "//") { raw = "https:" + raw }
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") { return "" }
	u.Scheme = "https"
	return u.String()
}

func huyaEmoticonResources() []resource.Resource {
	out := make([]resource.Resource, 0, len(huyaEmoticonDefinitions))
	for _, item := range huyaEmoticonDefinitions {
		token := "/{" + item.code
		out = append(out, resource.Resource{PlatformID:"huya", SourceID:"common", Type:resource.TypeEmoticon, ID:item.code, Name:token, ImageURL:"https://a.msstatic.com/huya/main/emot_png/"+item.code+".png"})
	}
	return out
}

func extractHuyaEmoticons(content string, catalog *resource.Catalog) []eventstream.EmoticonToken {
	if catalog == nil || content == "" { return nil }
	out := make([]eventstream.EmoticonToken, 0)
	for _, definition := range huyaEmoticonDefinitions {
		token := "/{" + definition.code
		if !strings.Contains(content, token) { continue }
		item, ok := catalog.Find("huya", "common", resource.TypeEmoticon, definition.code)
		if !ok || item.ImageURL == "" { continue }
		out = append(out, eventstream.EmoticonToken{Text:token, ResourceID:"common:"+definition.code, URL:item.ImageURL})
	}
	return out
}

func huyaCookieUID(cookie string, fallback int64) int64 {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || (key != "udb_uid" && key != "yyuid") { continue }
		if id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && id > 0 { return id }
	}
	return fallback
}

func buildHuyaGetPropsListCommand(uid int64) []byte {
	var user tarsWriter
	user.int64(0, uid); user.string(1, ""); user.string(2, ""); user.string(3, "webh5&1.0.0&websocket"); user.string(4, "")
	var request tarsWriter
	request.head(1, tarsStructBegin); request.data = append(request.data, user.data...); request.head(0, tarsStructEnd)
	request.string(2, ""); request.int32(3, 1); request.string(4, ""); request.int32(5, 0); request.int64(6, 0); request.int64(7, 0); request.int64(8, 0)
	var attributes tarsWriter
	attributes.stringBytesMap(0, map[string][]byte{"tReq":request.data})
	var packet tarsWriter
	packet.int32(1, 3); packet.int32(2, 0); packet.int32(3, 0); packet.int32(4, 1)
	packet.string(5, "PropsUIServer"); packet.string(6, "getPropsList"); packet.bytes(7, attributes.data); packet.int32(8, 5000)
	packet.stringStringMap(9, map[string]string{}); packet.stringStringMap(10, map[string]string{})
	wup := make([]byte, 4+len(packet.data)); binary.BigEndian.PutUint32(wup[:4], uint32(len(wup))); copy(wup[4:], packet.data)
	var command tarsWriter
	command.int32(0, 3); command.bytes(1, wup)
	return command.data
}

func (r *tarsReader) readStringBytesMapTag(tag byte) (map[string][]byte, error) {
	header, err := r.find(tag); if err != nil { return nil, err }
	if header.typ != tarsMap { return nil, nil }
	count := r.readInt32(0, -1); if count < 0 || count > 4096 { return nil, nil }
	values := make(map[string][]byte, count)
	for i:=int32(0); i<count; i++ {
		key := r.readStringTag(0, "")
		value, valueErr := r.readBytesTag(1); if valueErr != nil { return nil, valueErr }
		if key != "" && value != nil { values[key] = value }
	}
	return values, nil
}

func parseHuyaGiftListResponse(wup []byte) []resource.Resource {
	if len(wup) < 5 {
		return nil
	}
	// Huya's WUP response length prefix is not consistent across captures:
	// some frames include the four-byte prefix, while others report only the
	// packet body length. Match the reference client's bounded 4+length read
	// and tolerate bytes trailing the declared WUP payload.
	declaredLength := int(binary.BigEndian.Uint32(wup[:4]))
	if declaredLength <= 0 {
		return nil
	}
	end := 4 + declaredLength
	if end > len(wup) {
		end = len(wup)
	}
	if end <= 4 {
		return nil
	}
	packet := tarsReader{data: wup[4:end]}
	if packet.readInt32Tag(1, -1) != 3 || packet.readStringTag(6, "") != "getPropsList" {
		return nil
	}
	buffer, err := packet.readBytesTag(7)
	if err != nil {
		return nil
	}
	attributes := tarsReader{data: buffer}
	values, err := attributes.readStringBytesMapTag(0)
	if err != nil {
		return nil
	}
	responseBytes := values["tRsp"]
	if len(responseBytes) == 0 {
		return nil
	}

	// GetPropsListRsp 是 TARS struct，礼物列表位于 tag 1。
	response := tarsReader{data: responseBytes}
	if err := response.structBegin(0); err != nil {
		return nil
	}
	count := response.readListCountTag(1)
	if count < 0 || count > 4096 {
		return nil
	}
	out := make([]resource.Resource, 0, count)
	for i := 0; i < count; i++ {
		element, elementErr := response.head()
		if elementErr != nil || element.typ != tarsStructBegin {
			return nil
		}
		id := response.readInt32Tag(1, 0)
		name := strings.TrimSpace(response.readStringTag(2, ""))
		identities, identityErr := response.readStructListTag(16)
		if identityErr != nil {
			return nil
		}
		icon36, icon24, icon18, iconGIF := "", "", "", ""
		for _, identity := range identities {
			// Read TARS fields in ascending tag order; apply size priority across all identities.
			icon18 = firstHuyaNonEmpty(icon18, normalizeHuyaResourceURL(identity.readStringTag(2, "")))
			icon24 = firstHuyaNonEmpty(icon24, normalizeHuyaResourceURL(identity.readStringTag(3, "")))
			iconGIF = firstHuyaNonEmpty(iconGIF, normalizeHuyaResourceURL(identity.readStringTag(4, "")))
			icon36 = firstHuyaNonEmpty(icon36, normalizeHuyaResourceURL(identity.readStringTag(17, "")))
		}
		image := firstHuyaNonEmpty(icon36, icon24, icon18, iconGIF)
		_ = response.skip(tarsStructBegin)
		if id > 0 && image != "" {
			out = append(out, resource.Resource{
				PlatformID: "huya",
				Type:       resource.TypeGift,
				ID:         strconv.Itoa(int(id)),
				Name:       name,
				ImageURL:   image,
			})
		}
	}
	return out
}

func firstHuyaNonEmpty(values ...string) string {
	for _, value := range values { if value = strings.TrimSpace(value); value != "" { return value } }
	return ""
}

func (a *Adapter) cacheGiftResources(roomID string, items []resource.Resource) {
	if a == nil || a.mediaCatalog == nil || len(items)==0 { return }
	for _, item := range items { item.PlatformID="huya"; item.SourceID=roomID; a.mediaCatalog.Register(item) }
	a.mediaCatalog.MarkRefreshed("huya", roomID, resource.TypeGift, time.Now())
}

