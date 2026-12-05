package desktop

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/dongguo4812/My-LiveHub/app/internal/music"
)

const htmlAudioTimeupdateRawMessageType = "mylivehub:html-audio-timeupdate"
const htmlAudioTimeupdateRawMessageNoopType = "mylivehub:html-audio-timeupdate-noop"
const htmlAudioTimeupdateRawMessageProbe = "mylivehub:html-audio-timeupdate-probe"

// AttachHTMLAudioPlayback connects the MusicService command port to the main
// WebView. Kept as a package helper (not a bound service method) so the Wails
// binding generator never attempts to expose a Go callback parameter.
func AttachHTMLAudioPlayback(service *MusicService, app *application.App) {
	if service == nil {
		return
	}
	service.useHTMLAudioPlayback()
	service.setHTMLAudioEventEmitter(func(name string, data any) {
		if app == nil {
			return
		}
		if window, ok := app.Window.GetByName("main-window"); ok {
			window.EmitEvent(name, data)
		}
	})
	service.setPlaybackSnapshotEmitter(func(snapshot music.PlaybackSnapshot) {
		if app == nil { return }
		if window, ok := app.Window.GetByName("main-window"); ok {
			window.EmitEvent("music:playback:snapshot", snapshot)
		}
		if window, ok := app.Window.GetByName("music-lyrics-overlay"); ok {
			window.EmitEvent("music:playback:snapshot", snapshot)
		}
	})
}

type htmlAudioTimeupdateRawMessage struct {
	Type       string `json:"type"`
	SessionID  uint64 `json:"session_id"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
}

func parseHTMLAudioTimeupdateRawMessage(message string) (htmlAudioTimeupdateRawMessage, bool) {
	if len(message) == 0 || len(message) > 512 {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	var payload htmlAudioTimeupdateRawMessage
	if err := json.Unmarshal([]byte(message), &payload); err != nil {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	if (payload.Type != htmlAudioTimeupdateRawMessageType && payload.Type != htmlAudioTimeupdateRawMessageNoopType) ||
		payload.SessionID == 0 ||
		payload.PositionMS < 0 ||
		payload.DurationMS < 0 {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	return payload, true
}

// HandleHTMLAudioTimeupdateRawMessage receives the high-frequency media clock
// over WebView2's native WebMessage channel. Unlike a Wails binding call, this
// does not create an HTTP request that Chromium's DevTools Network domain retains.
func HandleHTMLAudioTimeupdateRawMessage(service *MusicService, windowName, message, origin, topOrigin string) bool {
	if service == nil || windowName != "main-window" || !isTrustedHTMLAudioMainOrigin(origin, topOrigin) {
		return false
	}
	if message == htmlAudioTimeupdateRawMessageProbe {
		htmlAudioDiagNativeNoopMessage()
		return true
	}
	payload, ok := parseHTMLAudioTimeupdateRawMessage(message)
	if !ok {
		return false
	}
	if payload.Type == htmlAudioTimeupdateRawMessageNoopType {
		htmlAudioDiagNativeNoopMessage()
		return true
	}
	_ = service.ReportHTMLAudioEvent(payload.SessionID, "timeupdate", payload.PositionMS, payload.DurationMS, "")
	return true
}

func isTrustedHTMLAudioMainOrigin(origin, topOrigin string) bool {
	if origin == "" || topOrigin == "" {
		return false
	}
	originURL, err := url.Parse(origin)
	if err != nil {
		return false
	}
	topURL, err := url.Parse(topOrigin)
	if err != nil || !strings.EqualFold(originURL.Scheme, "http") ||
		!strings.EqualFold(topURL.Scheme, "http") ||
		!strings.EqualFold(originURL.Host, topURL.Host) {
		return false
	}
	switch strings.ToLower(originURL.Hostname()) {
	case "wails.localhost", "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}
