package kuaishou

import (
	"bytes"
	"compress/gzip"
	"testing"
	"strings"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

func testAppendVarint(value uint64) []byte {
	var result []byte
	for value >= 0x80 {
		result = append(result, byte(value)|0x80)
		value >>= 7
	}
	return append(result, byte(value))
}

func testVarintField(number int, value uint64) []byte {
	result := testAppendVarint(uint64(number << 3))
	return append(result, testAppendVarint(value)...)
}

func testBytesField(number int, value []byte) []byte {
	result := testAppendVarint(uint64(number<<3 | 2))
	result = append(result, testAppendVarint(uint64(len(value)))...)
	return append(result, value...)
}

func testStringField(number int, value string) []byte {
	return testBytesField(number, []byte(value))
}

func testKuaishouFeedFrame(t *testing.T, compression uint64) []byte {
	t.Helper()
	user := testStringField(1, "123456")
	user = append(user, testStringField(2, "快手观众")...)
	user = append(user, testStringField(3, "https://static.example/avatar.jpg")...)

	comment := testStringField(1, "comment-1")
	comment = append(comment, testBytesField(2, user)...)
	comment = append(comment, testStringField(3, "你好，My-LiveHub")...)
	comment = append(comment, testStringField(6, "#ff8800")...)
	// WebCommentFeed.senderState: junior assistant and fan-group intimacy level.
	audienceState := testVarintField(3, 2)
	audienceState = append(audienceState, testVarintField(4, 7)...)
	liveFansGroupState := testVarintField(1, 8)
	audienceState = append(audienceState, testBytesField(6, liveFansGroupState)...)
	comment = append(comment, testBytesField(8, audienceState)...)
	comment = append(comment, testVarintField(9, 1_700_000_000_000)...)

	like := testStringField(1, "like-1")
	like = append(like, testBytesField(2, user)...)

	gift := testStringField(1, "gift-1")
	gift = append(gift, testBytesField(2, user)...)
	gift = append(gift, testVarintField(3, 1_700_000_000_001)...)
	gift = append(gift, testVarintField(4, 88)...)
	gift = append(gift, testVarintField(8, 3)...)

	notice := testStringField(1, "notice-1")
	notice = append(notice, testBytesField(2, user)...)
	notice = append(notice, testVarintField(3, 1_700_000_000_002)...)
	notice = append(notice, testStringField(4, "快手观众关注了主播")...)

	share := testStringField(1, "share-1")
	share = append(share, testBytesField(2, user)...)
	share = append(share, testVarintField(3, 1_700_000_000_003)...)

	feed := testBytesField(5, comment)
	feed = append(feed, testBytesField(8, like)...)
	feed = append(feed, testBytesField(9, gift)...)
	feed = append(feed, testBytesField(11, notice)...)
	feed = append(feed, testBytesField(12, share)...)

	if compression == kuaishouCompressionGZIP {
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		if _, err := writer.Write(feed); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		feed = compressed.Bytes()
	}

	frame := testVarintField(1, kuaishouPayloadTypeFeedPush)
	frame = append(frame, testVarintField(2, compression)...)
	return append(frame, testBytesField(3, feed)...)
}

func TestDecodeKuaishouFeedPushMapsSharedEventTypes(t *testing.T) {
	events, err := decodeKuaishouSocketFrame(testKuaishouFeedFrame(t, 1), "7654321")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Fatalf("decoded %d events, want 5: %#v", len(events), events)
	}
	wantTypes := []string{"danmaku", "like", "gift", "follow", "share"}
	for index, want := range wantTypes {
		if events[index].Type != want {
			t.Errorf("event[%d].Type = %q, want %q", index, events[index].Type, want)
		}
		if events[index].PlatformID != "kuaishou" || events[index].RoomID != 7654321 {
			t.Errorf("event[%d] platform/room = %q/%d", index, events[index].PlatformID, events[index].RoomID)
		}
		if events[index].UserName != "快手观众" || events[index].UserID != 123456 || events[index].PlatformUserID != "123456" {
			t.Errorf("event[%d] user = %q/%d", index, events[index].UserName, events[index].UserID)
		}
	}
	if events[0].Content != "你好，My-LiveHub" || events[0].Color != 0xff8800 {
		t.Fatalf("unexpected danmaku payload: %#v", events[0])
	}
	if !events[0].IsModerator || events[0].FanMedalLevel != 8 {
		t.Fatalf("Kuaishou audience role/fan-group level not decoded: moderator=%t level=%d", events[0].IsModerator, events[0].FanMedalLevel)
	}
	if events[2].GiftID != 88 || events[2].GiftCount != 3 || events[2].GiftName != "礼物 #88" {
		t.Fatalf("unexpected gift payload: %#v", events[2])
	}
}

func TestDecodeKuaishouGzipFeedPush(t *testing.T) {
	events, err := decodeKuaishouSocketFrame(testKuaishouFeedFrame(t, kuaishouCompressionGZIP), "88")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 || events[0].Content != "你好，My-LiveHub" {
		t.Fatalf("gzip feed decoded incorrectly: %#v", events)
	}
}

func TestKuaishouOwnerIdentitySurvivesEventDecoding(t *testing.T) {
	const ownerID = "95808594583654944"
	user := testStringField(1, ownerID)
	user = append(user, testStringField(2, "东郭老贼来了")...)
	comment := testStringField(1, "owner-comment")
	comment = append(comment, testBytesField(2, user)...)
	comment = append(comment, testStringField(3, "点播 BV1aumozJE9Q")...)
	feed := testBytesField(5, comment)
	frame := testVarintField(1, kuaishouPayloadTypeFeedPush)
	frame = append(frame, testVarintField(2, kuaishouCompressionNone)...)
	frame = append(frame, testBytesField(3, feed)...)

	buffer := eventstream.NewBuffer()
	adapter := &Adapter{events: buffer, ownerPlatformID: ownerID}
	adapter.processSocketFrame(frame, "7654321")
	items := buffer.Snapshot()
	if len(items) != 1 {
		t.Fatalf("received %d events, want one", len(items))
	}
	if items[0].PlatformUserID != ownerID {
		t.Fatalf("raw platform user ID = %q, want %q", items[0].PlatformUserID, ownerID)
	}
	if !items[0].IsRoomOwner {
		t.Fatal("room owner was not recognized from the exact 17-digit platform ID")
	}
}

func TestKuaishouAdapterPublishesToSharedEventBuffer(t *testing.T) {
	bus := eventstream.NewBus()
	buffer := eventstream.NewBuffer(bus)
	received := make(chan eventstream.Event, 5)
	unsubscribe := buffer.Subscribe(func(event eventstream.Event) {
		received <- event
	})
	defer unsubscribe()

	adapter := &Adapter{
		events: buffer,
		ownerPlatformID: "123456",
		giftCatalog: map[int]kuaishouGiftInfo{
			88: {name: "小星星", imageURL: "https://static.example/gift.png"},
		},
	}
	adapter.processSocketFrame(testKuaishouFeedFrame(t, 1), "7654321")

	snapshot := buffer.Snapshot()
	if len(snapshot) != 5 {
		t.Fatalf("shared event history contains %d events, want 5", len(snapshot))
	}
	if snapshot[0].PlatformID != "kuaishou" || snapshot[0].Type != "danmaku" {
		t.Fatalf("unexpected shared history event: %#v", snapshot[0])
	}
	if !snapshot[0].IsRoomOwner { t.Fatal("room owner identity was not attached to the event") }
	if snapshot[2].GiftName != "小星星" || snapshot[2].GiftImageURL != "https://static.example/gift.png" {
		t.Fatalf("gift catalog metadata was not applied: %#v", snapshot[2])
	}
	for index := 0; index < 5; index++ {
		select {
		case <-received:
		default:
			t.Fatalf("shared event bus delivered only %d events", index)
		}
	}
}

func TestDecodeKuaishouIgnoresOtherSocketPayloadTypes(t *testing.T) {
	frame := testVarintField(1, 200)
	frame = append(frame, testVarintField(2, 1)...)
	frame = append(frame, testStringField(3, "join acknowledgement")...)
	events, err := decodeKuaishouSocketFrame(frame, "1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("non-feed payload generated events: %#v", events)
	}
}


func TestRegisterKuaishouEmoticonDirectoryFromGraphQL(t *testing.T) {
	catalog:=resource.NewCatalog()
	payload:=`{"data":{"visionBaseEmoticons":{"iconUrls":{"[微笑]":"//static.example/smile.png","[爱心]":"https://static.example/heart.png"}}}}`
	if err:=registerKuaishouEmoticonDirectory(strings.NewReader(payload),catalog);err!=nil { t.Fatal(err) }
	items:=catalog.List("kuaishou","common",resource.TypeEmoticon)
	if len(items)!=2 { t.Fatalf("registered %d emoticons, want 2: %#v",len(items),items) }
	smile,ok:=catalog.Find("kuaishou","common",resource.TypeEmoticon,"[微笑]")
	if !ok || smile.Name!="[微笑]" || smile.ImageURL!="https://static.example/smile.png" {
		t.Fatalf("unexpected normalized smile resource: %#v, found=%t",smile,ok)
	}
	if !catalog.IsFresh("kuaishou","common",resource.TypeEmoticon,time.Hour) {
		t.Fatal("successful GraphQL directory registration did not mark the catalog fresh")
	}
}

func TestKuaishouLiveDanmakuResolvesEmoticonTokens(t *testing.T) {
	catalog:=resource.NewCatalog()
	catalog.Register(resource.Resource{PlatformID:"kuaishou",SourceID:"common",Type:resource.TypeEmoticon,ID:"[微笑]",Name:"[微笑]",ImageURL:"https://static.example/smile.png"})
	buffer:=eventstream.NewBuffer()
	adapter:=&Adapter{events:buffer,mediaCatalog:catalog,giftCatalog:map[int]kuaishouGiftInfo{}}
	user:=testStringField(1,"123456")
	user=append(user,testStringField(2,"快手观众")...)
	comment:=testStringField(1,"comment-emoticon")
	comment=append(comment,testBytesField(2,user)...)
	comment=append(comment,testStringField(3,"你好[微笑]")...)
	feed:=testBytesField(5,comment)
	frame:=testVarintField(1,kuaishouPayloadTypeFeedPush)
	frame=append(frame,testVarintField(2,kuaishouCompressionNone)...)
	frame=append(frame,testBytesField(3,feed)...)
	adapter.processSocketFrame(frame,"7654321")
	items:=buffer.Snapshot()
	if len(items)!=1 { t.Fatalf("received %d events, want 1",len(items)) }
	if items[0].Content!="你好[微笑]" || len(items[0].Emoticons)!=1 {
		t.Fatalf("live danmaku did not resolve its emoticon: %#v",items[0])
	}
	if items[0].Emoticons[0].Text!="[微笑]" || items[0].Emoticons[0].URL!="https://static.example/smile.png" {
		t.Fatalf("unexpected live emoticon token: %#v",items[0].Emoticons[0])
	}
}
