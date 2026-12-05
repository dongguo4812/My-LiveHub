package logging

import (
	"sync"
	"time"
)

const maxRateLimitKeys = 4096

// RateLimiter allows the first occurrence of a key and suppresses identical
// occurrences until the interval has elapsed. It is safe for concurrent use.
type RateLimiter struct {
	mu sync.Mutex
	last map[string]time.Time
	now func() time.Time
	calls uint64
}

func NewRateLimiter() *RateLimiter {
	return newRateLimiter(time.Now)
}

func newRateLimiter(now func() time.Time) *RateLimiter {
	if now == nil {
		now = time.Now
	}
	return &RateLimiter{last: make(map[string]time.Time), now: now}
}

// Allow reports whether a log entry with key should be written. A non-positive
// interval disables suppression. Old keys are pruned and the key set is bounded
// so messages containing changing values cannot grow memory indefinitely.
func (r *RateLimiter) Allow(key string, interval time.Duration) bool {
	if r == nil || interval <= 0 {
		return true
	}
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()

	if previous, exists := r.last[key]; exists && now.Sub(previous) < interval {
		return false
	}
	r.last[key] = now
	r.calls++
	if r.calls%128 == 0 || len(r.last) > maxRateLimitKeys {
		for existingKey, lastSeen := range r.last {
			if now.Sub(lastSeen) >= interval {
				delete(r.last, existingKey)
			}
		}
	}
	if len(r.last) > maxRateLimitKeys {
		var oldestKey string
		var oldestTime time.Time
		for existingKey, lastSeen := range r.last {
			if oldestKey == "" || lastSeen.Before(oldestTime) {
				oldestKey, oldestTime = existingKey, lastSeen
			}
		}
		delete(r.last, oldestKey)
	}
	return true
}
