package streamcapture

import (
	"reflect"
	"testing"
)

func TestExtractRTMPURLs(t *testing.T) {
	input := []byte(`noise rtmp://ali.push.yximgs.com/live/stream-abc123?sign=xyz\x00 tail`)
	got := ExtractRTMPURLs(input)
	want := []string{"rtmp://ali.push.yximgs.com/live/stream-abc123?sign=xyz"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractRTMPURLs() = %#v, want %#v", got, want)
	}

	escaped := []byte(`payload rtmp:\/\/ali.push.yximgs.com\/live\/stream-escaped?sign=abc" tail`)
	got = ExtractRTMPURLs(escaped)
	want = []string{"rtmp://ali.push.yximgs.com/live/stream-escaped?sign=abc"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractRTMPURLs() escaped = %#v, want %#v", got, want)
	}
}

func TestParseRTMPURL(t *testing.T) {
	got, ok := ParseRTMPURL("rtmp://ali.push.yximgs.com/live/stream-abc123?sign=xyz&expire=123")
	if !ok {
		t.Fatal("expected valid Kuaishou-style RTMP URL")
	}
	if got.Server != "rtmp://ali.push.yximgs.com/live" {
		t.Fatalf("server = %q", got.Server)
	}
	if got.Key != "stream-abc123?sign=xyz&expire=123" {
		t.Fatalf("key = %q", got.Key)
	}
	if !hasAuthParameters(got.Key) {
		t.Fatal("expected signed stream key to be recognized")
	}
}

func TestParseRTMPURLAcceptsShortNonEmptyKeys(t *testing.T) {
	got, ok := ParseRTMPURL("rtmp://ali.push.yximgs.com/live/key1")
	if !ok {
		t.Fatal("expected a non-empty short stream key to be accepted")
	}
	if got.Key != "key1" {
		t.Fatalf("key = %q, want %q", got.Key, "key1")
	}
}

func TestParseRTMPURLRejectsPlaybackURLs(t *testing.T) {
	for _, raw := range []string{
		"rtmp://ali.push.yximgs.com/live/stream-test.m3u8",
		"rtmp://ali.push.yximgs.com/live/stream-test.flv",
		"rtmp://ali.push.yximgs.com/live/playlist",
	} {
		if _, ok := ParseRTMPURL(raw); ok {
			t.Errorf("ParseRTMPURL(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestParseRTMPURLRejectsInvalidTargets(t *testing.T) {
	for _, raw := range []string{
		"https://ali.push.yximgs.com/live/stream-abc123?sign=xyz",
		"rtmp://localhost/live/stream-abc123",
		"rtmp://127.0.0.1/live/stream-abc123",
		"rtmp://ali.push.yximgs.com/stream-",
		"rtmp://user:pass@ali.push.yximgs.com/live/stream-abc123",
	} {
		if _, ok := ParseRTMPURL(raw); ok {
			t.Errorf("ParseRTMPURL(%q) unexpectedly succeeded", raw)
		}
	}
}
