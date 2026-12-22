package kuaishou

import (
	"bytes"
	"compress/gzip"
	"testing"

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
		if events[index].UserName != "快手观众" || events[index].UserID != 123456 {
			t.Errorf("event[%d] user = %q/%d", index, events[index].UserName, events[index].UserID)
		}
	}
	if events[0].Content != "你好，My-LiveHub" || events[0].Color != 0xff8800 {
		t.Fatalf("unexpected danmaku payload: %#v", events[0])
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
