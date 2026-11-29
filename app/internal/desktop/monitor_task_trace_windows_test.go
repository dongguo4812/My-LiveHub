//go:build windows

package desktop

import (
 "encoding/json"
 "testing"
 "time"
)

func TestObserveWebView2HeapGrowthRequiresSustainedIncrease(t *testing.T){
 s:=&MonitorService{}
 mib:=uint64(1<<20)
 values:=[]uint64{100*mib,110*mib,120*mib,130*mib}
 for i,value:=range values{if s.observeWebView2HeapGrowth("target",value){t.Fatalf("triggered too early at sample %d",i+1)}}
 if !s.observeWebView2HeapGrowth("target",140*mib){t.Fatal("expected a trigger after sustained growth exceeded 32 MiB")}
 if s.observeWebView2HeapGrowth("target",150*mib){t.Fatal("triggered again without a new baseline window")}
}
func TestObserveWebView2NativeGrowthRequiresThresholdAndCooldown(t *testing.T){
 s:=&MonitorService{}
 mib:=uint64(1<<20)
 values:=[]uint64{500*mib,530*mib,560*mib,590*mib}
 for i,value:=range values{if s.observeWebView2NativeGrowth(value){t.Fatalf("triggered too early at sample %d",i+1)}}
 if !s.observeWebView2NativeGrowth(610*mib){t.Fatal("expected a trigger after native growth exceeded 96 MiB")}
 s.mu.Lock();state:=s.webView2NativeGrowth;state.LastSnapshotAt=time.Now();s.webView2NativeGrowth=state;s.mu.Unlock()
 values=[]uint64{620*mib,650*mib,680*mib,710*mib,740*mib}
 for i,value:=range values{if s.observeWebView2NativeGrowth(value){t.Fatalf("cooldown ignored at sample %d",i+1)}}
}

func TestObserveWebView2DOMGrowthTriggersOnSustainedNodeIncrease(t *testing.T){
 s:=&MonitorService{}
 values:=[]uint64{1000,1100,1200,1300}
 for i,nodes:=range values{if s.observeWebView2DOMGrowth("target",nodes,40){t.Fatalf("triggered too early at sample %d",i+1)}}
 if !s.observeWebView2DOMGrowth("target",1500,40){t.Fatal("expected a trigger after DOM nodes increased by 500")}
}

func TestObserveGoHeapGrowthRequiresSustainedIncrease(t *testing.T){
 s:=&MonitorService{}
 mib:=uint64(1<<20)
 values:=[]uint64{100*mib,110*mib,120*mib,130*mib}
 for i,value:=range values{if s.observeGoHeapGrowth(value){t.Fatalf("triggered too early at sample %d",i+1)}}
 if !s.observeGoHeapGrowth(170*mib){t.Fatal("expected a trigger after Go HeapAlloc increased by 70 MiB")}
 if s.observeGoHeapGrowth(180*mib){t.Fatal("triggered again during the six-hour cooldown")}
}

func TestClassifyWebView2WindowIncludesStandaloneScene(t *testing.T) {
 cases := []struct{ title, rawURL, want string }{
  {title:"My-LiveHub",rawURL:"http://localhost:8769/#/scene/demo",want:"scene-window"},
  {title:"My-LiveHub",rawURL:"http://localhost:8769/#/danmaku/overlay",want:"danmaku-overlay"},
  {title:"My-LiveHub",rawURL:"http://localhost:8769/#/music/lyrics-overlay",want:"music-lyrics-overlay"},
  {title:"External",rawURL:"https://example.com/",want:"unknown"},
 }
 for _,tc:=range cases {
  if got:=classifyWebView2Window(tc.title,tc.rawURL);got!=tc.want {
   t.Errorf("classifyWebView2Window(%q, %q) = %q, want %q",tc.title,tc.rawURL,got,tc.want)
  }
 }
}

func TestParseWebView2FrameProcessEvents(t *testing.T) {
	events := []json.RawMessage{
		json.RawMessage(`{"name":"TracingStartedInBrowser","args":{"data":{"frames":[{"frame":"main-frame","processId":101},{"frame":"starting-frame"}]}}}`),
		json.RawMessage(`{"name":"ProcessReadyInBrowser","args":{"data":{"frame":"starting-frame","processId":202}}}`),
		json.RawMessage(`{"name":"FrameCommittedInBrowser","args":{"data":{"frame":"main-frame","processId":303}}}`),
		json.RawMessage(`{"name":"SomeUnrelatedEvent","args":{"data":{"frame":"ignored","processId":404}}}`),
		json.RawMessage(`{"name":"ProcessReadyInBrowser","args":{"data":{"frame":"missing-pid"}}}`),
		json.RawMessage(`{malformed-json`),
	}
	diag := WebView2FrameMappingDiagnostics{}
	got := parseWebView2FrameProcessEvents(events, &diag)
	if got["main-frame"] != 303 { t.Fatalf("FrameCommitted mapping = %d, want latest PID 303", got["main-frame"]) }
	if got["starting-frame"] != 202 { t.Fatalf("ProcessReady mapping = %d, want PID 202", got["starting-frame"]) }
	if _, ok := got["ignored"]; ok { t.Fatal("unrelated trace event was incorrectly mapped") }
	if _, ok := got["missing-pid"]; ok { t.Fatal("frame without processId was incorrectly mapped") }
	if diag.MetadataEventCount != 1 || diag.ProcessReadyEventCount != 2 || diag.FrameCommittedEventCount != 1 {
		t.Fatalf("unexpected event counts: metadata=%d ready=%d committed=%d", diag.MetadataEventCount, diag.ProcessReadyEventCount, diag.FrameCommittedEventCount)
	}
	if diag.MalformedEventCount != 1 { t.Fatalf("malformed count = %d, want 1", diag.MalformedEventCount) }
	if diag.MappedFrameCount != 2 { t.Fatalf("mapped frame count = %d, want 2", diag.MappedFrameCount) }
	if len(diag.RawMappingEvents) != 4 { t.Fatalf("raw mapping event count = %d, want 4", len(diag.RawMappingEvents)) }
}

func TestParseWebView2FrameProcessEventsHandlesEmptyAndMissingData(t *testing.T) {
	events := []json.RawMessage{
		json.RawMessage(`{"name":"TracingStartedInBrowser","args":{"data":{"frames":[]}}}`),
		json.RawMessage(`{"name":"ProcessReadyInBrowser","args":{"data":{}}}`),
		json.RawMessage(`{"name":"FrameCommittedInBrowser","args":{}}`),
	}
	diag := WebView2FrameMappingDiagnostics{}
	got := parseWebView2FrameProcessEvents(events, &diag)
	if len(got) != 0 { t.Fatalf("expected no mappings, got %v", got) }
	if diag.MetadataEventCount != 1 || diag.ProcessReadyEventCount != 1 || diag.FrameCommittedEventCount != 0 {
		t.Fatalf("unexpected event counts: %+v", diag)
	}
	if diag.MappedFrameCount != 0 { t.Fatalf("mapped frame count = %d, want 0", diag.MappedFrameCount) }
}

