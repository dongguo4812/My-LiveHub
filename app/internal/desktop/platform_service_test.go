package desktop

import (
	"context"
	"testing"\n\t"net/url"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
)

func TestSimulateBilibiliInteractionEventsUseSharedSimulationPipeline(t *testing.T) {
	service := NewPlatformService(nil, eventstream.NewBuffer())
	tests := []struct {
		name string
		kind string
		content string
		amount float64
		duration int
		level int
		months int
	}{
		{name: "SC", kind: "super_chat", content: "模拟留言", amount: 30, duration: 60},
		{name: "guard", kind: "guard", amount: 198, level: 3, months: 3},
		{name: "follow", kind: "follow"},
		{name: "welcome", kind: "welcome"},
	}
	for _, tc := range tests {
		event, err := service.SimulatePlatformEventWithMediaResources("bilibili", tc.kind, 123, "模拟用户", tc.content, "", 0, 0, tc.amount, tc.duration, tc.level, tc.months, 0, "", "", nil)
		if err != nil { t.Fatalf("%s simulation failed: %v", tc.name, err) }
		if event.Type != tc.kind || event.Source != "simulation" || !event.IsSimulation || event.PlatformID != "bilibili" {
			t.Fatalf("%s event did not use shared simulation pipeline: %+v", tc.name, event)
		}
		if event.Amount != tc.amount || event.Duration != tc.duration || event.GuardLevel != tc.level || event.Months != tc.months {
			t.Fatalf("%s payload mismatch: %+v", tc.name, event)
		}
	}
}

func TestSimulatePlatformEventWithResourceKeepsGiftMetadata(t *testing.T) {
	service := NewPlatformService(nil, eventstream.NewBuffer())
	event, err := service.SimulatePlatformEventWithResource("bilibili", "gift", 7, "viewer", "", "小心心", 2, 0.1, 0, 0, 0, 0, 30607, "https://img.test/gift.png", "30607")
	if err != nil { t.Fatal(err) }
	if event.GiftID != 30607 || event.GiftResourceID != "30607" || event.GiftImageURL != "https://img.test/gift.png" {
		t.Fatalf("simulation did not preserve selected gift: %+v", event)
	}
}

func TestGetMediaResourcesFiltersPlatformTypeAndKeyword(t *testing.T) {
	catalog := resource.NewCatalog()
	for _, item := range []resource.Resource{
		{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeGift, ID: "30607", Name: "小心心", ImageURL: "https://img.test/heart.png"},
		{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeGift, ID: "30608", Name: "辣条", ImageURL: "https://img.test/latiao.png"},
		{PlatformID: "douyin", SourceID: "123", Type: resource.TypeGift, ID: "30607", Name: "小心心", ImageURL: "https://img.test/douyin.png"},
		{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeEmoticon, ID: "[dog]", Name: "[dog]", ImageURL: "https://img.test/dog.png"},
	} {
		if !catalog.Register(item) { t.Fatalf("failed to register resource: %+v", item) }
	}
	service := NewPlatformService(nil, eventstream.NewBuffer(), catalog)
	got := service.GetMediaResources("bilibili", "gift", "心", 10)
	if len(got) != 1 || got[0].ID != "30607" || got[0].ImageURL != "https://img.test/heart.png" {
		t.Fatalf("unexpected filtered resources: %+v", got)
	}
	if got := service.GetMediaResources("bilibili", "emoticon", "", 10); len(got) != 1 || got[0].ID != "[dog]" {
		t.Fatalf("unexpected emoticon resources: %+v", got)
	}
	if got := service.GetMediaResources("douyin", "gift", "", 10); len(got) != 1 || got[0].ImageURL != "https://img.test/douyin.png" {
		t.Fatalf("platform filter leaked resources: %+v", got)
	}
	if got := service.GetMediaResources("bilibili", "unknown", "", 10); len(got) != 0 {
		t.Fatalf("unsupported resource type should be empty: %+v", got)
	}
	if got := service.GetMediaResources("bilibili", "gift", "", 0); len(got) != 2 { t.Fatalf("unbounded catalog query did not return all gifts: %+v", got) }
	if got := service.GetMediaResources("bilibili", "gift", "", 1); len(got) != 1 {
		t.Fatalf("limit was not applied: %+v", got)
	}
}

func TestSimulatePlatformEventResolvesSelectedEmoticonsFromCatalog(t *testing.T) {
	catalog := resource.NewCatalog()
	catalog.Register(resource.Resource{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeEmoticon, ID: "[dog]", Name: "[dog]", ImageURL: "https://img.test/dog.png", Width: 24, Height: 24})
	catalog.Register(resource.Resource{PlatformID: "douyin", SourceID: "456", Type: resource.TypeEmoticon, ID: "[dog]", Name: "[dog]", ImageURL: "https://img.test/douyin-dog.png"})
	service := NewPlatformService(nil, eventstream.NewBuffer(), catalog)

	event, err := service.SimulatePlatformEventWithMediaResources("bilibili", "danmaku", 7, "viewer", "hello[dog]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{"123\x00[dog]", "not-in-catalog"})
	if err != nil { t.Fatal(err) }
	if len(event.Emoticons) != 1 || event.Emoticons[0].URL != "https://img.test/dog.png" || event.Emoticons[0].Width != 24 || event.Emoticons[0].ResourceID != "123:[dog]" {
		t.Fatalf("simulated emoticons were not resolved from the selected platform catalog: %+v", event.Emoticons)
	}

	plain, err := service.SimulatePlatformEventWithMediaResources("bilibili", "danmaku", 7, "viewer", "hello", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{"123\x00[dog]"})
	if err != nil { t.Fatal(err) }
	if len(plain.Emoticons) != 0 { t.Fatalf("unused selected emoticon should not be attached: %+v", plain.Emoticons) }
}

func TestSimulatePlatformEventDistinguishesSameEmoticonIDAcrossScopes(t *testing.T) {
	catalog := resource.NewCatalog()
	catalog.Register(resource.Resource{PlatformID: "bilibili", SourceID: "common", Type: resource.TypeEmoticon, ID: "same-id", Name: "[dog]", ImageURL: "https://img.test/common-dog.png"})
	catalog.Register(resource.Resource{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeEmoticon, ID: "same-id", Name: "[dog]", ImageURL: "https://img.test/room-dog.png"})
	service := NewPlatformService(nil, eventstream.NewBuffer(), catalog)

	roomEvent, err := service.SimulatePlatformEventWithMediaResources("bilibili", "danmaku", 7, "viewer", "[dog]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{"123\x00same-id"})
	if err != nil { t.Fatal(err) }
	if len(roomEvent.Emoticons) != 1 || roomEvent.Emoticons[0].URL != "https://img.test/room-dog.png" || roomEvent.Emoticons[0].ResourceID != "123:same-id" {
		t.Fatalf("room-scoped emoticon resolved incorrectly: %+v", roomEvent.Emoticons)
	}

	commonEvent, err := service.SimulatePlatformEventWithMediaResources("bilibili", "danmaku", 7, "viewer", "[dog]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{"common\x00same-id"})
	if err != nil { t.Fatal(err) }
	if len(commonEvent.Emoticons) != 1 || commonEvent.Emoticons[0].URL != "https://img.test/common-dog.png" || commonEvent.Emoticons[0].ResourceID != "common:same-id" {
		t.Fatalf("common emoticon resolved incorrectly: %+v", commonEvent.Emoticons)
	}
}
func TestSimulatePlatformEventUsesOneResourceForSameNameAcrossScopes(t *testing.T) {
	catalog := resource.NewCatalog()
	catalog.Register(resource.Resource{PlatformID: "bilibili", SourceID: "common", Type: resource.TypeEmoticon, ID: "same-id", Name: "[dog]", ImageURL: "https://img.test/common-dog.png"})
	catalog.Register(resource.Resource{PlatformID: "bilibili", SourceID: "123", Type: resource.TypeEmoticon, ID: "same-id", Name: "[dog]", ImageURL: "https://img.test/room-dog.png"})
	service := NewPlatformService(nil, eventstream.NewBuffer(), catalog)

	event, err := service.SimulatePlatformEventWithMediaResources("bilibili", "danmaku", 7, "viewer", "[dog][dog]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{"common\x00same-id", "123\x00same-id"})
	if err != nil { t.Fatal(err) }
	if len(event.Emoticons) != 1 || event.Emoticons[0].URL != "https://img.test/common-dog.png" || event.Emoticons[0].ResourceID != "common:same-id" {
		t.Fatalf("same-name emoticon token resolved to multiple resources: %+v", event.Emoticons)
	}
}


type simulatorCapabilityAdapter struct { id string; capabilities platform.PlatformCapabilities }
func (a *simulatorCapabilityAdapter) ID() string { return a.id }
func (a *simulatorCapabilityAdapter) Connect(context.Context) error { return nil }
func (a *simulatorCapabilityAdapter) Disconnect(context.Context) error { return nil }
func (a *simulatorCapabilityAdapter) Capabilities() platform.PlatformCapabilities { return a.capabilities }

func TestSimulatorRejectsEventsNotDeclaredByPlatform(t *testing.T) {
	manager := platform.NewManager()
	adapter := &simulatorCapabilityAdapter{id: "kuaishou", capabilities: platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{{Type: "danmaku", Label: "弹幕"}}}}
	if err := manager.Register(adapter); err != nil { t.Fatal(err) }
	service := NewPlatformService(manager, eventstream.NewBuffer())
	if _, err := service.SimulatePlatformEvent("kuaishou", "super_chat", 1, "viewer", "", "", 0, 0, 0, 0, 0, 0); err == nil { t.Fatal("unsupported platform event should be rejected") }
	if event, err := service.SimulatePlatformEvent("kuaishou", "danmaku", 1, "viewer", "hello", "", 0, 0, 0, 0, 0, 0); err != nil || event.Type != "danmaku" { t.Fatalf("declared event was rejected: event=%+v err=%v", event, err) }
}


func TestSimulateHuyaEventsUsePlatformCapabilitiesAndSharedPipeline(t *testing.T) {
	manager := platform.NewManager()
	adapter := &simulatorCapabilityAdapter{
		id: "huya",
		capabilities: platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{
			{Type: "danmaku", Label: "弹幕"},
			{Type: "gift", Label: "礼物"},
		}},
	}
	if err := manager.Register(adapter); err != nil { t.Fatal(err) }
	buffer := eventstream.NewBuffer()
	service := NewPlatformService(manager, buffer)

	danmaku, err := service.SimulatePlatformEventWithMediaResources("huya", "danmaku", 9580859458, "虎牙模拟观众", "虎牙模拟弹幕", "", 0, 0, 0, 0, 0, 0, 0, "", "", nil)
	if err != nil { t.Fatalf("Huya danmaku simulation failed: %v", err) }
	if danmaku.PlatformID != "huya" || danmaku.Type != "danmaku" || danmaku.Source != "simulation" || !danmaku.IsSimulation {
		t.Fatalf("Huya danmaku did not retain platform/simulation identity: %+v", danmaku)
	}
	if danmaku.PlatformUserID != "" || danmaku.UserID != 9580859458 {
		t.Fatalf("Huya simulated user ID was not preserved: %+v", danmaku)
	}

	gift, err := service.SimulatePlatformEventWithMediaResources("huya", "gift", 9580859458, "虎牙模拟观众", "", "虎牙礼物", 3, 0.1, 0, 0, 0, 0, 88001, "https://img.test/huya-gift.png", "88001", nil)
	if err != nil { t.Fatalf("Huya gift simulation failed: %v", err) }
	if gift.PlatformID != "huya" || gift.Type != "gift" || gift.GiftID != 88001 || gift.GiftResourceID != "88001" || gift.GiftImageURL != "https://img.test/huya-gift.png" || gift.GiftCount != 3 || gift.TotalPrice < 0.299 || gift.TotalPrice > 0.301 {
		t.Fatalf("Huya gift simulation metadata mismatch: %+v", gift)
	}

	manualGift, err := service.SimulatePlatformEventWithMediaResources("huya", "gift", 9580859458, "虎牙模拟观众", "", "手动填写礼物", 1, 0, 0, 0, 0, 0, 0, "", "", nil)
	if err != nil { t.Fatalf("Huya gift simulation without catalog failed: %v", err) }
	if manualGift.GiftName != "手动填写礼物" || manualGift.GiftID != 0 || manualGift.GiftImageURL != "" {
		t.Fatalf("manual Huya gift metadata mismatch: %+v", manualGift)
	}

	events := buffer.Snapshot()
	if len(events) != 3 || events[0].PlatformID != "huya" || events[1].PlatformID != "huya" || events[2].PlatformID != "huya" {
		t.Fatalf("Huya simulation events did not enter the shared buffer: %+v", events)
	}
}

func TestHuyaSimulatorRejectsUndeclaredEventTypes(t *testing.T) {
	manager := platform.NewManager()
	if err := manager.Register(&simulatorCapabilityAdapter{id: "huya", capabilities: platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{
		{Type: "danmaku", Label: "弹幕"}, {Type: "gift", Label: "礼物"},
	}}}); err != nil { t.Fatal(err) }
	service := NewPlatformService(manager, eventstream.NewBuffer())
	if _, err := service.SimulatePlatformEvent("huya", "super_chat", 1, "viewer", "not supported", "", 0, 0, 0, 0, 0, 0); err == nil {
		t.Fatal("Huya simulator must reject event types not declared by the adapter")
	}
}


func TestSimulateHuyaCustomEmoticonImageUsesSharedEventPipeline(t *testing.T) {
	manager := platform.NewManager()
	if err := manager.Register(&simulatorCapabilityAdapter{id: "huya", capabilities: platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{
		{Type: "danmaku", Label: "弹幕"}, {Type: "gift", Label: "礼物"},
	}}}); err != nil { t.Fatal(err) }
	buffer := eventstream.NewBuffer()
	service := NewPlatformService(manager, buffer)
	selected := "simulation\\x00" + url.QueryEscape("[表情]") + "|" + url.QueryEscape("https://img.test/huya-emoticon.png")
	event, err := service.SimulatePlatformEventWithMediaResources("huya", "danmaku", 9580859458, "虎牙模拟观众", "你好[表情]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{selected})
	if err != nil { t.Fatalf("Huya custom emoticon simulation failed: %v", err) }
	if len(event.Emoticons) != 1 || event.Emoticons[0].Text != "[表情]" || event.Emoticons[0].URL != "https://img.test/huya-emoticon.png" {
		t.Fatalf("Huya simulated emoticon image was not attached: %+v", event.Emoticons)
	}
	if event.PlatformID != "huya" || event.Source != "simulation" || !event.IsSimulation {
		t.Fatalf("Huya simulated emoticon lost platform/simulation identity: %+v", event)
	}
}

func TestSimulateHuyaCustomEmoticonRejectsNonHTTPImageURL(t *testing.T) {
	manager := platform.NewManager()
	if err := manager.Register(&simulatorCapabilityAdapter{id: "huya", capabilities: platform.PlatformCapabilities{SimulatorEvents: []platform.SimulatorEventCapability{{Type: "danmaku", Label: "弹幕"}}}}); err != nil { t.Fatal(err) }
	service := NewPlatformService(manager, eventstream.NewBuffer())
	selected := "simulation\\x00" + url.QueryEscape("[表情]") + "|" + url.QueryEscape("file:///C:/secret.png")
	event, err := service.SimulatePlatformEventWithMediaResources("huya", "danmaku", 1, "viewer", "[表情]", "", 0, 0, 0, 0, 0, 0, 0, "", "", []string{selected})
	if err != nil { t.Fatalf("invalid optional emoticon should not fail event simulation: %v", err) }
	if len(event.Emoticons) != 0 { t.Fatalf("non-HTTP image URL must not be attached: %+v", event.Emoticons) }
}
