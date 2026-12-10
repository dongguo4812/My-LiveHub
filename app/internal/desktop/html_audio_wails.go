package desktop

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const htmlAudioTimeupdateRawMessageType = "mylivehub:html-audio-timeupdate"
const htmlAudioEventRawMessageType = "mylivehub:html-audio-event"
const htmlAudioTimeupdateRawMessageNoopType = "mylivehub:html-audio-timeupdate-noop"
const htmlAudioTimeupdateRawMessageProbe = "mylivehub:html-audio-timeupdate-probe"
const frontendHeartbeatRawMessageType = "mylivehub:frontend-heartbeat"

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
}

type htmlAudioTimeupdateRawMessage struct {
	Type       string `json:"type"`
	Event      string `json:"event,omitempty"`
	EventID    string `json:"event_id,omitempty"`
	SessionID  uint64 `json:"session_id"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Message    string `json:"message,omitempty"`
}

func parseHTMLAudioTimeupdateRawMessage(message string) (htmlAudioTimeupdateRawMessage, bool) {
	if len(message) == 0 || len(message) > 2048 {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	var payload htmlAudioTimeupdateRawMessage
	if err := json.Unmarshal([]byte(message), &payload); err != nil {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	if payload.SessionID == 0 || payload.PositionMS < 0 || payload.DurationMS < 0 {
		return htmlAudioTimeupdateRawMessage{}, false
	}
	switch payload.Type {
	case htmlAudioTimeupdateRawMessageType, htmlAudioTimeupdateRawMessageNoopType:
		if payload.Event != "" && payload.Event != "timeupdate" { return htmlAudioTimeupdateRawMessage{}, false }
		payload.Event = "timeupdate"
	case htmlAudioEventRawMessageType:
		switch payload.Event {
		case "loadstart", "playing", "pause", "durationchange", "waiting", "stalled", "ended", "error", "autoplayblocked":
		default:
			return htmlAudioTimeupdateRawMessage{}, false
		}
		if len(payload.Message) > 1024 { return htmlAudioTimeupdateRawMessage{}, false }
	default:
		return htmlAudioTimeupdateRawMessage{}, false
	}
	return payload, true
}

// HandleHTMLAudioTimeupdateRawMessage receives the high-frequency media clock
// over WebView2's native WebMessage channel. Unlike a Wails binding call, this
// does not create an HTTP request that Chromium's DevTools Network domain retains.
func HandleHTMLAudioTimeupdateRawMessage(service *MusicService, windowName, message, origin, topOrigin string) bool {
	if service == nil || windowName != "main-window" {
		return false
	}
	// RawMessageHandler broadcasts every WebView message to each consumer.
	// Ignore unrelated message types before validation/parsing so heartbeat and
	// other subsystem messages are never reported as malformed HTMLAudio input.
	if message != htmlAudioTimeupdateRawMessageProbe {
		var header struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(message), &header) != nil {
			return false
		}
		switch header.Type {
		case htmlAudioTimeupdateRawMessageType, htmlAudioTimeupdateRawMessageNoopType, htmlAudioEventRawMessageType:
		default:
			return false
		}
	}
	if !isTrustedHTMLAudioMainOrigin(origin, topOrigin) {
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
	_ = service.ReportHTMLAudioEvent(payload.SessionID, payload.Event, payload.PositionMS, payload.DurationMS, payload.Message)
	return true
}

func HandleFrontendHeartbeatRawMessage(service *MonitorService, windowName, message, origin, topOrigin string) bool {
	if service == nil || windowName != "main-window" || !isTrustedHTMLAudioMainOrigin(origin, topOrigin) || len(message) == 0 || len(message) > 256 {
		return false
	}
	var payload struct { Type string `json:"type"` }
	if err := json.Unmarshal([]byte(message), &payload); err != nil || payload.Type != frontendHeartbeatRawMessageType {
		return false
	}
	service.RecordFrontendHeartbeat()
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
