package platform

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/dongguo4812/My-LiveHub/app/internal/events"
)

// FanMedalEvidence is a platform-resolved proof of a viewer's medal for the
// broadcaster of the room that produced the event. Providers must leave
// Verified false when medal ownership or room scope cannot be established.
type FanMedalEvidence struct {
	PlatformID string
	RoomID     int
	UserID     string
	OwnerID    string
	Present    bool
	Verified   bool
	Level      int
	Name       string
}

// FanMedalProvider resolves medal evidence using only its own platform's data.
type FanMedalProvider interface {
	ResolveFanMedal(context.Context, events.Event) (FanMedalEvidence, error)
}

// FanMedalProviderFunc adapts a function to FanMedalProvider.
type FanMedalProviderFunc func(context.Context, events.Event) (FanMedalEvidence, error)

func (f FanMedalProviderFunc) ResolveFanMedal(ctx context.Context, event events.Event) (FanMedalEvidence, error) {
	return f(ctx, event)
}

// FanMedalAuthorizer is the shared permission engine used by request features.
// Music and video pass their own module-level policy; platform-specific
// resolution remains isolated behind the provider registry.
type FanMedalAuthorizer struct {
	providers map[string]FanMedalProvider
}

func NewFanMedalAuthorizer(providers map[string]FanMedalProvider) *FanMedalAuthorizer {
	copy := make(map[string]FanMedalProvider, len(providers))
	for id, provider := range providers {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != "" && provider != nil {
			copy[id] = provider
		}
	}
	return &FanMedalAuthorizer{providers: copy}
}

// Authorize grants the broadcaster an unconditional bypass. Every other
// viewer must present verified medal evidence matching this event's platform,
// room and user. Moderators receive no special treatment.
func (a *FanMedalAuthorizer) Authorize(ctx context.Context, event events.Event, required bool, minimumLevel int) (int, error) {
	if !required {
		return 0, nil
	}
	if ctx == nil { ctx = context.Background() }
	if event.Source == "simulation" || event.IsSimulation {
		return 0, errors.New("模拟事件不能作为粉丝牌权限凭据")
	}
	if event.IsRoomOwner {
		return 0, nil
	}
	if minimumLevel < 1 || minimumLevel > 120 {
		return 0, errors.New("粉丝牌最低等级配置无效")
	}
	platformID := strings.ToLower(strings.TrimSpace(event.PlatformID))
	if platformID == "" || event.RoomID <= 0 {
		return 0, errors.New("直播平台或房间信息缺失，无法验证粉丝牌")
	}
	if a == nil {
		return 0, errors.New("粉丝牌权限引擎不可用")
	}
	provider := a.providers[platformID]
	if provider == nil {
		return 0, fmt.Errorf("%s 平台粉丝牌验证器不可用", platformID)
	}
	evidence, err := provider.ResolveFanMedal(ctx, event)
	if err != nil {
		return 0, fmt.Errorf("%s 粉丝牌验证失败：%w", platformID, err)
	}
	if !evidence.Verified {
		return 0, errors.New("粉丝牌归属或房间信息未经验证")
	}
	if strings.ToLower(strings.TrimSpace(evidence.PlatformID)) != platformID {
		return 0, errors.New("粉丝牌平台不匹配")
	}
	if evidence.RoomID != event.RoomID {
		return 0, errors.New("粉丝牌不属于当前直播间")
	}
	ownerID := strings.TrimSpace(evidence.OwnerID)
	if ownerID == "" || ownerID == "0" {
		return 0, errors.New("无法确认粉丝牌所属主播")
	}
	expectedUserID := strings.TrimSpace(event.PlatformUserID)
	if expectedUserID == "" && event.UserID > 0 {
		expectedUserID = strconv.Itoa(event.UserID)
	}
	if expectedUserID == "" || expectedUserID == "0" || strings.TrimSpace(evidence.UserID) != expectedUserID {
		return 0, errors.New("粉丝牌用户身份不匹配")
	}
	if !evidence.Present || evidence.Level < 1 || evidence.Level > 120 {
		return 0, errors.New("用户未持有当前主播的粉丝牌")
	}
	if evidence.Level < minimumLevel {
		return evidence.Level, fmt.Errorf("粉丝牌等级不足（当前 %d 级，要求 %d 级）", evidence.Level, minimumLevel)
	}
	return evidence.Level, nil
}
