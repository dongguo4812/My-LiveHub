package desktop

import (
	"encoding/json"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ExecWindowJSON dispatches a JSON payload into exactly one WebView window.
// It uses Wails' native ExecJS bridge, not an HTTP binding or app-wide event.
func ExecWindowJSON(window application.Window, eventName string, payload any) {
	if window == nil || eventName == "" { return }
	name, err := json.Marshal(eventName)
	if err != nil { return }
	data, err := json.Marshal(payload)
	if err != nil { return }
	window.ExecJS("window.dispatchEvent(new CustomEvent(" + string(name) + ", { detail: " + string(data) + " }));")
}
