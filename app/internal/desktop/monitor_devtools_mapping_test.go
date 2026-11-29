//go:build windows

package desktop

import (
	"encoding/json"
	"testing"
)

func TestParseWebView2FrameProcessEventsUsesTimelineFramePID(t *testing.T) {
	const frameID = "84C5C485224C35461E04F4B89EFB6EA4"
	events := []json.RawMessage{
		json.RawMessage(`{"name":"Paint","cat":"devtools.timeline","pid":10916,"args":{"data":{"frame":"84C5C485224C35461E04F4B89EFB6EA4","nodeId":173}}}`),
	}
	diag := WebView2FrameMappingDiagnostics{}
	got := parseWebView2FrameProcessEvents(events, &diag)
	if got[frameID] != 10916 {
		t.Fatalf("expected frame %s to map to renderer PID 10916, got %#v", frameID, got)
	}
	if diag.TimelineFrameEventCount != 1 {
		t.Fatalf("expected one timeline frame mapping event, got %d", diag.TimelineFrameEventCount)
	}
}

func TestParseWebView2FrameProcessEventsKeepsBrowserMetadataMapping(t *testing.T) {
	const frameID = "frame-from-browser-metadata"
	events := []json.RawMessage{
		json.RawMessage(`{"name":"TracingStartedInBrowser","cat":"__metadata","pid":20268,"args":{"data":{"frames":[{"frame":"frame-from-browser-metadata","processId":7808}]}}}`),
	}
	diag := WebView2FrameMappingDiagnostics{}
	got := parseWebView2FrameProcessEvents(events, &diag)
	if got[frameID] != 7808 {
		t.Fatalf("expected browser metadata to map frame to PID 7808, got %#v", got)
	}
	if diag.MetadataEventCount != 1 {
		t.Fatalf("expected metadata event count 1, got %d", diag.MetadataEventCount)
	}
}
