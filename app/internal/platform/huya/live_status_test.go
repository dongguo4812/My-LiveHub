package huya

import (
	"encoding/json"
	"testing"
)

func TestResolveHuyaLiveStatusUsesExplicitRoomStatus(t *testing.T) {
	tests := []struct {
		name string
		realLiveStatus string
		liveStatus string
		hasStream bool
		want string
	}{
		{name: "real live status on", realLiveStatus: "ON", want: "live"},
		{name: "real live status off overrides stale stream", realLiveStatus: "OFF", hasStream: true, want: "offline"},
		{name: "legacy live status on", liveStatus: "ON", want: "live"},
		{name: "stream fallback", hasStream: true, want: "live"},
		{name: "no stream", want: "offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var profile roomProfile
			profile.Data.RealLiveStatus = tt.realLiveStatus
			profile.Data.LiveStatus = tt.liveStatus
			if tt.hasStream {
				profile.Data.Stream = &struct {
					Base []struct {
						ChannelID flexInt `json:"lChannelId"`
					} `json:"baseSteamInfoList"`
				}{Base: []struct {
					ChannelID flexInt `json:"lChannelId"`
				}{{ChannelID: 1}}}
			}
			if got := resolveHuyaLiveStatus(profile); got != tt.want {
				t.Fatalf("resolveHuyaLiveStatus() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRoomProfileParsesHuyaRealLiveStatus(t *testing.T) {
	const payload = `{"status":200,"data":{"realLiveStatus":"ON","liveStatus":"OFF"}}`
	var profile roomProfile
	if err := json.Unmarshal([]byte(payload), &profile); err != nil {
		t.Fatalf("unmarshal room profile: %v", err)
	}
	if got := resolveHuyaLiveStatus(profile); got != "live" {
		t.Fatalf("resolved status = %q, want live", got)
	}
}
