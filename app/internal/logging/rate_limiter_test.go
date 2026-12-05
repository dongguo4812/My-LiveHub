package logging

import (
	"fmt"
	"testing"
	"time"
)

func TestRateLimiterAllowsFirstAndRepeatsAfterInterval(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	limiter := newRateLimiter(func() time.Time { return now })

	if !limiter.Allow("same message", time.Minute) {
		t.Fatal("first occurrence should be allowed")
	}
	now = now.Add(59 * time.Second)
	if limiter.Allow("same message", time.Minute) {
		t.Fatal("duplicate inside the interval should be suppressed")
	}
	now = now.Add(time.Second)
	if !limiter.Allow("same message", time.Minute) {
		t.Fatal("message should be allowed again after one minute")
	}
}

func TestRateLimiterKeepsKeysIndependent(t *testing.T) {
	now := time.Now()
	limiter := newRateLimiter(func() time.Time { return now })
	if !limiter.Allow("module A: ready", time.Minute) {
		t.Fatal("first key should be allowed")
	}
	if !limiter.Allow("module B: ready", time.Minute) {
		t.Fatal("different module key should be independent")
	}
}

func TestRateLimiterBoundsChangingKeys(t *testing.T) {
	now := time.Now()
	limiter := newRateLimiter(func() time.Time { return now })
	for i := 0; i < maxRateLimitKeys+100; i++ {
		limiter.Allow(fmt.Sprintf("message-%d", i), time.Minute)
	}
	if got := len(limiter.last); got > maxRateLimitKeys {
		t.Fatalf("rate limiter retained %d keys; maximum is %d", got, maxRateLimitKeys)
	}
}

func TestRateLimiterAllowsWhenIntervalDisabled(t *testing.T) {
	limiter := NewRateLimiter()
	if !limiter.Allow("message", 0) || !limiter.Allow("message", 0) {
		t.Fatal("non-positive interval should allow every occurrence")
	}
}
