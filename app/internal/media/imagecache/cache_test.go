package imagecache

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheKeyRestrictsHostsAndSchemes(t *testing.T) {
	for _, raw := range []string{
		"http://i0.hdslb.com/bfs/live/test.png",
		"https://example.com/test.png",
	} {
		if _, _, err := cacheKey(raw,BilibiliURLPolicy); err == nil { t.Fatalf("expected URL to be rejected: %s", raw) }
	}
	key, ext, err := cacheKey("https://i0.hdslb.com/bfs/live/test.png",BilibiliURLPolicy)
	if err != nil || len(key) != 64 || ext != ".png" { t.Fatalf("unexpected cache key: %q %q %v", key, ext, err) }
}


func TestKuaishouURLPolicyAllowsOfficialImageCDNs(t *testing.T) {
	for _, raw := range []string{
		"https://yximgs.com/gift.png",
		"https://p1.a.yximgs.com/live/gift.webp",
		"https://static.yximgs.com/emoticon/icon.png",
		"https://www.kuaishou.com/assets/icon.png",
		"https://live.kuaishou.com/assets/gift.png",
	} {
		u, err := url.Parse(raw)
		if err != nil || !KuaishouURLPolicy(u) {
			t.Errorf("expected official Kuaishou image URL to be accepted: %s (%v)", raw, err)
		}
	}
}

func TestKuaishouURLPolicyRejectsUntrustedURLs(t *testing.T) {
	for _, raw := range []string{
		"http://p1.a.yximgs.com/gift.png",
		"https://example.com/gift.png",
		"https://yximgs.com.attacker.test/gift.png",
		"https://notyximgs.com/gift.png",
		"https://kuaishou.com.attacker.test/icon.png",
		"https://user@p1.a.yximgs.com/gift.png",
		"https://p1.a.yximgs.com:8443/gift.png",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("invalid test URL %s: %v", raw, err)
		}
		if KuaishouURLPolicy(u) {
			t.Errorf("expected untrusted URL to be rejected: %s", raw)
		}
	}
}

func TestKuaishouCachePolicyIsRegisteredByPlatform(t *testing.T) {
	manager, err := NewWithPolicies(t.TempDir(), nil, map[string]URLPolicy{
		"bilibili": BilibiliURLPolicy,
		"kuaishou": KuaishouURLPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cacheKey("https://p1.a.yximgs.com/gift.png", manager.policies["kuaishou"]); err != nil {
		t.Fatalf("Kuaishou image URL was rejected by its registered cache policy: %v", err)
	}
	if _, _, err := cacheKey("https://p1.a.yximgs.com/gift.png", manager.policies["bilibili"]); err == nil {
		t.Fatal("Bilibili policy unexpectedly accepted a Kuaishou CDN URL")
	}
}

func TestPlatformPoliciesAreSeparated(t *testing.T){m,err:=NewWithPolicies(t.TempDir(),nil,map[string]URLPolicy{"bilibili":BilibiliURLPolicy,"other":func(u *url.URL)bool{return u.Scheme=="https"&&u.Hostname()=="cdn.other.test"}});if err!=nil{t.Fatal(err)};if m.CachedURLFor("bilibili","https://cdn.other.test/a.png")!=""{t.Fatal("Bilibili accepted other CDN")};if m.CachedURLFor("other","https://i0.hdslb.com/a.png")!=""{t.Fatal("other accepted Bilibili CDN")}}
func TestServeHTTPOnlyServesCacheFilesAndFallsBack(t *testing.T) {
	root := t.TempDir()
	fallback := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	m, err := New(root, fallback)
	if err != nil { t.Fatal(err) }
	key := strings.Repeat("a", 64)
	path := filepath.Join(root, "bilibili", key+".png")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, []byte("image"), 0o600); err != nil { t.Fatal(err) }
	req := httptest.NewRequest(http.MethodGet, routePrefix+"bilibili/"+key+".png", nil)
	res := httptest.NewRecorder()
	m.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Body.String() != "image" { t.Fatalf("unexpected cache response: %d %q", res.Code, res.Body.String()) }
	res = httptest.NewRecorder()
	m.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if res.Code != http.StatusNoContent { t.Fatalf("fallback was not called: %d", res.Code) }
}

func TestCacheFileIdentityFollowsImageURLAndPreservesHistory(t *testing.T) {
	policy := BilibiliURLPolicy
	oldURL := "https://i0.hdslb.com/a.png?token=one"
	newURL := "https://i0.hdslb.com/b.png?token=two"

	oldKey, oldExt, err := cacheKeyForResource(oldURL, "bilibili:common:emoji_331", policy)
	if err != nil { t.Fatal(err) }
	newKey, newExt, err := cacheKeyForResource(newURL, "bilibili:common:emoji_331", policy)
	if err != nil { t.Fatal(err) }
	if oldKey == newKey { t.Fatal("a changed image URL must receive a new immutable cache file") }
	if oldExt != newExt { t.Fatalf("unexpected extensions: %s and %s", oldExt, newExt) }

	// The same URL is shared even when referenced by different logical resources.
	sharedKey, sharedExt, err := cacheKeyForResource(oldURL, "bilibili:room_123:emoji_9", policy)
	if err != nil { t.Fatal(err) }
	if sharedKey != oldKey || sharedExt != oldExt {
		t.Fatal("the same source URL should reuse one image file across resources")
	}

	root := t.TempDir()
	oldPath := filepath.Join(root, "bilibili", oldKey+oldExt)
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(oldPath, []byte("historical image"), 0o600); err != nil { t.Fatal(err) }
	manager, err := New(root, nil)
	if err != nil { t.Fatal(err) }
	if got := manager.CachedURLForResource("bilibili", "common:emoji_331", oldURL); got != routePrefix+"bilibili/"+oldKey+oldExt {
		t.Fatalf("historical image cache URL = %q", got)
	}
	if got := manager.CachedURLForResource("bilibili", "common:emoji_331", newURL); got != "" {
		t.Fatalf("uncached replacement should fall back to original URL, got %q", got)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("historical image file was removed: %v", err)
	}
}

func TestCacheFilesAreIsolatedByPlatform(t *testing.T) {
	root := t.TempDir()
	manager, err := NewWithPolicies(root, nil, map[string]URLPolicy{
		"bilibili": BilibiliURLPolicy,
		"other": func(u *url.URL) bool { return u.Scheme == "https" && u.Hostname() == "cdn.other.test" },
	})
	if err != nil { t.Fatal(err) }
	key, ext, err := cacheKey("https://i0.hdslb.com/shared.png", BilibiliURLPolicy)
	if err != nil { t.Fatal(err) }
	for _, platformID := range []string{"bilibili", "other"} {
		dir := filepath.Join(root, platformID)
		if err := os.MkdirAll(dir, 0o755); err != nil { t.Fatal(err) }
		if err := os.WriteFile(filepath.Join(dir, key+ext), []byte(platformID), 0o600); err != nil { t.Fatal(err) }
	}
	for _, tc := range []struct{ platform, want string }{{"bilibili", "bilibili"}, {"other", "other"}} {
		req := httptest.NewRequest(http.MethodGet, routePrefix+tc.platform+"/"+key+ext, nil)
		res := httptest.NewRecorder()
		manager.ServeHTTP(res, req)
		if res.Code != http.StatusOK || res.Body.String() != tc.want { t.Fatalf("%s served %d %q", tc.platform, res.Code, res.Body.String()) }
	}
	req := httptest.NewRequest(http.MethodGet, routePrefix+"unknown/"+key+ext, nil)
	res := httptest.NewRecorder()
	manager.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound { t.Fatalf("unknown platform route returned %d", res.Code) }
}

func TestImageExtensionUsesDetectedImageFormat(t *testing.T) {
	for _, tc := range []struct { header, detected, want string; ok bool }{
		{"image/jpeg", "image/png", ".png", true},
		{"image/png; charset=binary", "application/octet-stream", ".png", true},
		{"image/webp", "application/octet-stream", ".webp", true},
		{"text/html", "text/html; charset=utf-8", "", false},
		{"image/png", "text/html; charset=utf-8", "", false},
	} {
		got, ok := imageExtension(tc.header, tc.detected)
		if got != tc.want || ok != tc.ok { t.Errorf("imageExtension(%q, %q) = %q, %v; want %q, %v", tc.header, tc.detected, got, ok, tc.want, tc.ok) }
	}
}

func TestCachedURLFindsFileByDetectedExtension(t *testing.T) {
	root := t.TempDir()
	manager, err := New(root, nil)
	if err != nil { t.Fatal(err) }
	raw := "https://i0.hdslb.com/bfs/live/image"
	key, _, err := cacheKey(raw, BilibiliURLPolicy)
	if err != nil { t.Fatal(err) }
	platformRoot := filepath.Join(root, "bilibili")
	if err := os.MkdirAll(platformRoot, 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(platformRoot, key+".png"), []byte("png"), 0o600); err != nil { t.Fatal(err) }
	want := routePrefix + "bilibili/" + key + ".png"
	if got := manager.CachedURLFor("bilibili", raw); got != want { t.Fatalf("cached URL = %q, want %q", got, want) }
}


func TestRefreshStatsCountsImageFilesByPlatformWithoutModifyingCache(t *testing.T) {
	root := t.TempDir()
	manager, err := NewWithPolicies(root, nil, map[string]URLPolicy{"bilibili": BilibiliURLPolicy, "other": func(*url.URL) bool { return true }})
	if err != nil { t.Fatal(err) }
	files := map[string]string{
		filepath.Join(root, "bilibili", strings.Repeat("a", 64)+".png"): "12345",
		filepath.Join(root, "bilibili", "nested", strings.Repeat("b", 64)+".webp"): "123",
		filepath.Join(root, "bilibili", ".download-temp"): "ignored",
		filepath.Join(root, "other", strings.Repeat("c", 64)+".jpg"): "12",
		filepath.Join(root, "other", "notes.txt"): "ignored",
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { t.Fatal(err) }
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil { t.Fatal(err) }
	}
	manager.RefreshStats()
	if !manager.WaitForStats(2*time.Second) { t.Fatal("background cache stats scan did not complete") }
	got := manager.GetStats()
	if !got.Ready || got.TotalFiles != 3 || got.TotalBytes != 10 { t.Fatalf("unexpected totals: %+v", got) }
	if len(got.Platforms) != 2 || got.Platforms[0].PlatformID != "bilibili" || got.Platforms[0].FileCount != 2 || got.Platforms[0].Bytes != 8 {
		t.Fatalf("unexpected platform stats: %+v", got.Platforms)
	}
	for path, content := range files {
		if b, err := os.ReadFile(path); err != nil || string(b) != content { t.Fatalf("stats scan modified %s: %v", path, err) }
	}
}


func TestCleanupFailedUntilRemovesExpiredEntries(t *testing.T) {
	manager, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	manager.failedUntil["expired"] = now.Add(-time.Second)
	manager.failedUntil["active"] = now.Add(time.Minute)

	manager.mu.Lock()
	manager.cleanupFailedUntilLocked(now)
	manager.mu.Unlock()

	if _, ok := manager.failedUntil["expired"]; ok {
		t.Fatal("expired failure cooldown was not removed")
	}
	if _, ok := manager.failedUntil["active"]; !ok {
		t.Fatal("active failure cooldown was removed too early")
	}
	if manager.nextFailedCleanup.IsZero() {
		t.Fatal("next cleanup time was not scheduled")
	}
}

func TestRefreshStatsCanRefreshAfterNewCacheFilesAppear(t *testing.T) {
	root := t.TempDir()
	manager, err := New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	platformRoot := filepath.Join(root, "bilibili")
	if err := os.MkdirAll(platformRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	first := filepath.Join(platformRoot, strings.Repeat("a", 64)+".png")
	if err := os.WriteFile(first, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager.RefreshStats()
	if !manager.WaitForStats(2 * time.Second) {
		t.Fatal("initial background cache stats scan did not complete")
	}
	if got := manager.GetStats(); got.TotalFiles != 1 || got.TotalBytes != 5 {
		t.Fatalf("unexpected initial stats: %+v", got)
	}

	second := filepath.Join(platformRoot, strings.Repeat("b", 64)+".webp")
	if err := os.WriteFile(second, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager.RefreshStats()
	if !manager.WaitForStats(2 * time.Second) {
		t.Fatal("updated background cache stats scan did not complete")
	}
	if got := manager.GetStats(); got.TotalFiles != 2 || got.TotalBytes != 11 {
		t.Fatalf("statistics did not include the newly added cache file: %+v", got)
	}
}
