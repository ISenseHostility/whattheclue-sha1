// Package ratelimit provides in-memory token-bucket rate limiting. The
// application runs as a single replica, so process-local state is sufficient;
// limits reset when the process restarts.
package ratelimit

import (
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter holds a set of independent buckets identified by key.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
	enabled bool
	sweep   time.Time
}

// New creates a limiter. When enabled is false every request is allowed.
func New(enabled bool) *Limiter {
	return &Limiter{buckets: map[string]*bucket{}, now: time.Now, enabled: enabled}
}

// SetClock replaces the time source (tests).
func (l *Limiter) SetClock(now func() time.Time) { l.now = now }

// Allow consumes one token from the bucket for key, which holds at most limit
// tokens and refills at limit tokens per period. When the bucket is empty it
// returns false and how long to wait for the next token.
func (l *Limiter) Allow(key string, limit int, per time.Duration) (bool, time.Duration) {
	if !l.enabled || limit <= 0 {
		return true, 0
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > time.Minute {
		l.sweep = now
		for k, b := range l.buckets {
			if now.Sub(b.last) > time.Hour {
				delete(l.buckets, k)
			}
		}
	}
	rate := float64(limit) / per.Seconds()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(limit), last: now}
		l.buckets[key] = b
	} else {
		b.tokens = min(float64(limit), b.tokens+now.Sub(b.last).Seconds()*rate)
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / rate * float64(time.Second))
	return false, wait
}

// Size returns the number of tracked buckets.
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
