//go:build windows

package desktop

import "testing"

func TestClassifyWebView2Process(t *testing.T) {
	cases := []struct{ commandLine, want string }{
		{`msedgewebview2.exe --type=renderer --lang=en-US`, "renderer"},
		{`msedgewebview2.exe --type=gpu-process`, "gpu"},
		{`msedgewebview2.exe --type=utility --utility-sub-type=network.mojom.NetworkService`, "utility"},
		{`msedgewebview2.exe --embedded-browser-webview=1`, "browser"},
		{"", "unknown"},
	}
	for _, item := range cases {
		if got := classifyWebView2Process(item.commandLine); got != item.want {
			t.Errorf("classifyWebView2Process(%q) = %q, want %q", item.commandLine, got, item.want)
		}
	}
}
