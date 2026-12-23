package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/imagecache"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

type PlatformService struct {
	manager    *platform.Manager
	events     *eventstream.Buffer
	mediaCatalog *resource.Catalog
	imageCache *imagecache.Manager
	app        *application.App
	lightTheme bool
	unsubscribeEvents func()
	logger logging.Logger
}

func (s *PlatformService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "platform")
}

func ConfigurePlatformServiceLogger(s *PlatformService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *PlatformService) logf(format string, args ...any) {
	if s == nil { return }
	logger := s.logger
	if logger == nil { logger = logging.NewModuleLogger(nil, "platform") }
	logger.Info(fmt.Sprintf(format, args...))
}

func NewPlatformService(manager *platform.Manager, events *eventstream.Buffer, catalogs ...*resource.Catalog) *PlatformService {
	service := &PlatformService{manager: manager, events: events}
	if len(catalogs) > 0 { service.mediaCatalog = catalogs[0] }
	return service
}

// GetMediaResources returns a bounded, platform-isolated list for the simulator.
func (s *PlatformService) GetMediaResources(platformID, resourceType, keyword string, limit int) []resource.Resource {
	if s == nil || s.mediaCatalog == nil || strings.TrimSpace(platformID) == "" { return []resource.Resource{} }
	kind := resource.Type(resourceType)
	if kind != resource.TypeGift && kind != resource.TypeEmoticon { return []resource.Resource{} }
	if limit <= 0 { limit = 1000 } else if limit > 1000 { limit = 1000 }
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	items := s.mediaCatalog.List(strings.TrimSpace(platformID), "", kind)
	result := make([]resource.Resource, 0, min(limit, len(items)))
	for _, item := range items {
		if keyword != "" && !strings.Contains(strings.ToLower(item.Name), keyword) && !strings.Contains(strings.ToLower(item.ID), keyword) { continue }
		result = append(result, item)
		if len(result) >= limit { break }
	}
	return result
}

// SetApplication attaches the Wails application after service registration.
func (s *PlatformService) SetApplication(app *application.App, lightTheme bool) {
	if s == nil {
		return
	}
	s.app = app
	s.lightTheme = lightTheme
	if s.unsubscribeEvents == nil && s.events != nil {
		s.unsubscribeEvents = s.events.Subscribe(func(event eventstream.Event) {
			if s.app == nil { return }
			if window, ok := s.app.Window.GetByName("main-window"); ok {
				window.EmitEvent("platform:event", event)
			}
		})
	}
}

func (s *PlatformService) GetPlatforms() []platform.ConnectionSnapshot {
	if s == nil || s.manager == nil {
		return nil
	}
	return s.manager.Snapshot()
}

func (s *PlatformService) validateSimulatorEvent(platformID, eventType string) error {
	if s == nil || s.manager == nil { return nil }
	for _, item := range s.manager.Snapshot() {
		if item.PlatformID != platformID { continue }
		for _, capability := range item.Capabilities.SimulatorEvents {
			if capability.Type == eventType { return nil }
		}
		return fmt.Errorf("平台 %s 不支持模拟事件 %s", item.DisplayName, eventType)
	}
	return fmt.Errorf("平台 %s 尚未注册", platformID)
}

func (s *PlatformService) GetEvents() []eventstream.Event {
	if s == nil || s.events == nil {
		return nil
	}
	return s.events.Snapshot()
}

func (s *PlatformService) ConnectPlatform(platformID string) error {
	s.logf("[平台连接] 用户操作：ConnectPlatform")
	if s == nil || s.manager == nil {
		return errors.New("platform connection manager is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.manager.Connect(ctx, platformID)
}

func (s *PlatformService) DisconnectPlatform(platformID string) error {
	s.logf("[平台连接] 用户操作：DisconnectPlatform")
	if s == nil || s.manager == nil {
		return errors.New("platform connection manager is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.manager.Disconnect(ctx, platformID)
}

// OpenSimulatorWindow opens one independent simulator window per platform.
func (s *PlatformService) OpenSimulatorWindow(platformID string) error {
	s.logf("[平台连接] 用户操作：OpenSimulatorWindow")
	if s == nil || s.app == nil {
		return errors.New("simulator window service is unavailable")
	}
	platformID = strings.TrimSpace(platformID)
	if platformID == "" || s.manager == nil {
		return errors.New("请选择已注册的直播平台")
	}
	registered := false
	for _, item := range s.manager.Snapshot() {
		if item.PlatformID == platformID { registered = true; break }
	}
	if !registered { return fmt.Errorf("平台 %s 尚未注册", platformID) }
	name := "simulator-" + platformID
	if existing, ok := s.app.Window.GetByName(name); ok {
		existing.Show()
		existing.Focus()
		return nil
	}
	background := application.NewRGBA(18, 20, 27, 255)
	if s.lightTheme {
		background = application.NewRGBA(242, 243, 245, 255)
	}
	window := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: name, Title: platformID + " 互动模拟器", Width: 1080, Height: 780,
		MinWidth: 900, MinHeight: 640, BackgroundColour: background,
		URL: "/#/simulator/" + url.PathEscape(platformID),
	})
	window.Center()
	window.Show()
	return nil
}

// SimulatePlatformEvent injects a local event through the shared platform event pipeline.
func (s *PlatformService) SimulatePlatformEvent(
	platformID string,
	eventType string,
	userID int,
	userName string,
	content string,
	giftName string,
	giftCount int,
	unitPrice float64,
	amount float64,
	duration int,
	guardLevel int,
	months int,
) (eventstream.Event, error) {
	s.logf("[平台连接] 用户操作：SimulatePlatformEvent")
	if s == nil || s.events == nil {
		return eventstream.Event{}, errors.New("platform event service is unavailable")
	}
	return s.SimulatePlatformEventWithResource(platformID, eventType, userID, userName, content, giftName, giftCount, unitPrice, amount, duration, guardLevel, months, 0, "", "")
}

// SimulatePlatformEventWithResource carries the selected catalog identity and image URL into the shared event pipeline.
func (s *PlatformService) SimulatePlatformEventWithResource(platformID, eventType string, userID int, userName, content, giftName string, giftCount int, unitPrice, amount float64, duration, guardLevel, months, giftID int, giftImageURL string, giftResourceID string) (eventstream.Event, error) {
	s.logf("[平台连接] 用户操作：SimulatePlatformEventWithResource")
	return s.SimulatePlatformEventWithMediaResources(platformID, eventType, userID, userName, content, giftName, giftCount, unitPrice, amount, duration, guardLevel, months, giftID, giftImageURL, giftResourceID, nil)
}

// SimulatePlatformEventWithMediaResources resolves selected emoticon IDs from the platform catalog.
// The simulator never accepts arbitrary image URLs: event tokens are built from registered resources.
func (s *PlatformService) SimulatePlatformEventWithMediaResources(platformID, eventType string, userID int, userName, content, giftName string, giftCount int, unitPrice, amount float64, duration, guardLevel, months, giftID int, giftImageURL, giftResourceID string, emoticonResourceIDs []string) (eventstream.Event, error) {
	s.logf("[平台连接] 用户操作：SimulatePlatformEventWithMediaResources")
	if s == nil || s.events == nil { return eventstream.Event{}, errors.New("platform event service is unavailable") }
	if err := s.validateSimulatorEvent(platformID, eventType); err != nil { return eventstream.Event{}, err }
	var emoticons []eventstream.EmoticonToken
	if eventType == "danmaku" && len(emoticonResourceIDs) > 0 {
		// The simulator passes a composite sourceID/resourceID key so resources
		// with the same platform ID in different scopes remain distinguishable.
		seen := make(map[string]struct{}, len(emoticonResourceIDs))
		seenNames := make(map[string]struct{}, len(emoticonResourceIDs))
		for _, selectedKey := range emoticonResourceIDs {
			selectedKey = strings.TrimSpace(selectedKey)
			if selectedKey == "" { continue }
			if _, duplicate := seen[selectedKey]; duplicate { continue }
			seen[selectedKey] = struct{}{}
			sourceID, resourceID, hasSeparator := strings.Cut(selectedKey, "\x00")
			if !hasSeparator || sourceID == "" || resourceID == "" { continue }
			if platformID == "huya" && sourceID == "simulation" {
				// Huya's simulator can attach an explicit image to a literal token
				// without requiring a previously discovered live-room catalog item.
				textValue, imageValue, ok := strings.Cut(resourceID, "|")
				if !ok { continue }
				tokenText, textErr := url.QueryUnescape(textValue)
				imageURL, imageErr := url.QueryUnescape(imageValue)
				parsedURL, parseErr := url.ParseRequestURI(imageURL)
				if textErr != nil || imageErr != nil || parseErr != nil || tokenText == "" ||
					(parsedURL.Scheme != "https" && parsedURL.Scheme != "http") || parsedURL.Host == "" ||
					!strings.Contains(content, tokenText) { continue }
				if _, duplicate := seenNames[tokenText]; duplicate { continue }
				seenNames[tokenText] = struct{}{}
				emoticons = append(emoticons, eventstream.EmoticonToken{Text: tokenText, ResourceID: "huya:simulation", URL: parsedURL.String(), Width: 32, Height: 32})
				continue
			}
			if s.mediaCatalog == nil { continue }
			item, ok := s.mediaCatalog.Find(platformID, sourceID, resource.TypeEmoticon, resourceID)
			if !ok || item.Name == "" || item.ImageURL == "" || !strings.Contains(content, item.Name) { continue }
			// One text token must resolve to one image. Keep the first explicitly
			// selected resource when callers submit duplicate names from scopes.
			if _, duplicate := seenNames[item.Name]; duplicate { continue }
			seenNames[item.Name] = struct{}{}
			emoticons = append(emoticons, eventstream.EmoticonToken{Text: item.Name, ResourceID: item.SourceID + ":" + item.ID, URL: item.ImageURL, Width: item.Width, Height: item.Height})
		}
	}
	return s.events.AddSimulationEvent(platformID, eventstream.SimulationEventInput{
		Type: eventType, UserID: userID, UserName: userName, Content: content, GiftName: giftName,
		GiftCount: giftCount, UnitPrice: unitPrice, Amount: amount, Duration: duration,
		GuardLevel: guardLevel, Months: months, GiftID: giftID, GiftResourceID: giftResourceID, GiftImageURL: giftImageURL,
		Emoticons: emoticons,
	})
}

// SetMediaImageCache attaches the local image cache statistics provider.
func (s *PlatformService) SetMediaImageCache(cache *imagecache.Manager) {
	if s != nil { s.imageCache = cache }
}

// RefreshMediaCacheStats starts a non-blocking, read-only disk scan.
func (s *PlatformService) RefreshMediaCacheStats() {
	if s != nil && s.imageCache != nil { s.imageCache.RefreshStats() }
}

// GetMediaCacheStats returns the latest completed statistics snapshot.
func (s *PlatformService) GetMediaCacheStats() imagecache.CacheStats {
	if s == nil || s.imageCache == nil { return imagecache.CacheStats{Platforms: []imagecache.PlatformCacheStats{}} }
	return s.imageCache.GetStats()
}
