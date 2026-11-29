//go:build windows

package desktop

import (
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
