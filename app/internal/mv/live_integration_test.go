package mv

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func collectNestedMVTypes(value any, types *[]string) {
	switch item := value.(type) {
	case map[string]any:
		if mv, ok := item["mv"].(map[string]any); ok {
			if kind, ok := mv["type"].(string); ok {
				*types = append(*types, kind)
			}
		}
		for _, child := range item {
			collectNestedMVTypes(child, types)
		}
	case []any:
		for _, child := range item {
			collectNestedMVTypes(child, types)
		}
	}
}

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
		first func() (map[string]any, error)
		next func() (map[string]any, error)
	}{
		{"latest", func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "最新", 30, 0, "") }, func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "最新", 30, 30, "") }},
		{"popular", func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "最热", 30, 0, "") }, func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "最热", 30, 30, "") }},
		{"exclusive", func() (map[string]any, error) { return client.Exclusive(ctx, 30, 0, "") }, func() (map[string]any, error) { return client.Exclusive(ctx, 30, 30, "") }},
		{"top", func() (map[string]any, error) { return client.Top(ctx, "", 30, 0, "") }, func() (map[string]any, error) { return client.Top(ctx, "", 30, 30, "") }},
		{"all", func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "上升最快", 30, 0, "") }, func() (map[string]any, error) { return client.ListAll(ctx, "全部", "全部", "上升最快", 30, 30, "") }},
		{"native", func() (map[string]any, error) { return client.ListAll(ctx, "全部", "原生", "上升最快", 30, 0, "") }, func() (map[string]any, error) { return client.ListAll(ctx, "全部", "原生", "上升最快", 30, 30, "") }},
	}
	for _, check := range checks {
		first, firstErr := check.first()
		if firstErr != nil {
			t.Errorf("%s page 1: %v", check.name, firstErr)
			continue
		}
		second, secondErr := check.next()
		if secondErr != nil {
			t.Errorf("%s page 2: %v", check.name, secondErr)
			continue
		}
		firstItems := ExtractMVItems(first)
		secondItems := ExtractMVItems(second)
		if check.name == "exclusive" || check.name == "top" {
			firstJSON, _ := json.Marshal(first)
			secondJSON, _ := json.Marshal(second)
			if len(firstJSON) > 2500 { firstJSON = firstJSON[:2500] }
			if len(secondJSON) > 2500 { secondJSON = secondJSON[:2500] }
			t.Logf("%s raw page metadata: page1=%s page2=%s extracted_total=%d/%d", check.name, firstJSON, secondJSON, ExtractMVPage(first).Total, ExtractMVPage(second).Total)
		}
		if check.name == "native" {
			var returnedTypes []string
			collectNestedMVTypes(first, &returnedTypes)
			collectNestedMVTypes(second, &returnedTypes)
			if len(returnedTypes) == 0 {
				t.Errorf("native type filter returned no MV type metadata; cannot verify filtering")
				continue
			}
			for _, returnedType := range returnedTypes {
				if returnedType != "原生" {
					t.Errorf("native type filter leaked MV type %q; expected only 原生", returnedType)
				}
			}
			t.Logf("native type filter verified: %d MV records, all type=原生", len(returnedTypes))
			continue
		}
		if len(firstItems) == 0 || len(secondItems) == 0 {
			t.Errorf("%s pagination returned empty data: page1=%d page2=%d", check.name, len(firstItems), len(secondItems))
			continue
		}
		seen := make(map[string]struct{}, len(firstItems))
		for _, item := range firstItems {
			seen[item.ID] = struct{}{}
		}
		duplicates := 0
		for _, item := range secondItems {
			if _, exists := seen[item.ID]; exists {
				duplicates++
			}
		}
		if duplicates > 0 {
			t.Errorf("%s page 2 repeated %d items from page 1; offset pagination is not clean", check.name, duplicates)
			continue
		}
		t.Logf("%s pagination succeeded: page1=%d page2=%d repeated=%d", check.name, len(firstItems), len(secondItems), duplicates)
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
