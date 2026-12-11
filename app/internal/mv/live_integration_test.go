package mv

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveNetEaseMVEndpoints(t *testing.T) {
	if os.Getenv("MYLIVEHUB_MV_LIVE_TEST") != "1" {
		t.Skip("live test disabled")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	client := NewAPIClient(nil)
	search, err := client.Search(ctx, "周杰伦", 10, 0, "")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	items := ExtractMVItems(search)
	if len(items) == 0 {
		t.Fatalf("no parseable MV results: %#v", search)
	}
	t.Logf("search returned %d results; first=%s %s", len(items), items[0].ID, items[0].Title)

	checks := []struct {
		name string
		call func() (map[string]any, error)
	}{
		{"latest", func() (map[string]any, error) { return client.Latest(ctx, "", 5, "") }},
		{"all", func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "上升最快", 5, 0, "") }},
		{"exclusive", func() (map[string]any, error) { return client.Exclusive(ctx, 5, 0, "") }},
		{"personalized", func() (map[string]any, error) { return client.Personalized(ctx, "") }},
		{"top", func() (map[string]any, error) { return client.Top(ctx, "", 5, 0, "") }},
	}
	for _, check := range checks {
		result, callErr := check.call()
		if callErr != nil {
			t.Errorf("%s: %v", check.name, callErr)
		} else {
			t.Logf("%s returned %d items", check.name, len(ExtractMVItems(result)))
		}
	}
	if _, err := client.Detail(ctx, items[0].ID, ""); err != nil {
		t.Errorf("detail: %v", err)
	}

	playback, err := client.PlaybackURL(ctx, items[0].ID, 720, "")
	if err != nil {
		t.Fatalf("playback URL: %v", err)
	}
	playbackURL := findString(playback, "url")
	if playbackURL == "" {
		t.Fatalf("playback response has no URL: %#v", playback)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, playbackURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=0-1023")
	request.Header.Set("User-Agent", "Mozilla/5.0")
	request.Header.Set("Referer", "https://music.163.com/")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("open playback media URL: %v", err)
	}
	defer response.Body.Close()
	mediaHead, readErr := io.ReadAll(io.LimitReader(response.Body, 1024))
	if readErr != nil {
		t.Fatalf("read playback media response: %v", readErr)
	}
	contentType := strings.ToLower(response.Header.Get("Content-Type"))
	if (response.StatusCode != http.StatusPartialContent && response.StatusCode != http.StatusOK) ||
		len(mediaHead) == 0 ||
		(!strings.Contains(contentType, "video") && !strings.Contains(contentType, "octet-stream")) {
		t.Fatalf("playback media probe failed: status=%d content-type=%q bytes=%d", response.StatusCode, contentType, len(mediaHead))
	}
	t.Logf("playback media probe succeeded: status=%d content-type=%s bytes=%d", response.StatusCode, contentType, len(mediaHead))
}

func TestLiveNetEaseQRLoginBootstrap(t *testing.T) {
	if os.Getenv("MYLIVEHUB_MV_LIVE_TEST") != "1" {
		t.Skip("live test disabled")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	manager, err := NewAuthManager(&memoryCredentialStore{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := manager.BeginLogin(ctx)
	if err != nil {
		t.Fatalf("QR bootstrap: %v", err)
	}
	if session.ID == "" || session.QRCodeURL == "" || session.QRCodeDataURL == "" {
		t.Fatalf("incomplete QR session: %#v", session)
	}
	t.Logf("QR bootstrap succeeded; expires=%s", session.ExpiresAt.Format(time.RFC3339))
}
