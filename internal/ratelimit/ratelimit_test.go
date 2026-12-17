package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestBurstThenRefill(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	l := New(true)
	l.SetClock(func() time.Time { return now })

	for i := range 5 {
		if ok, _ := l.Allow("guess:p1", 5, time.Minute); !ok {
			t.Fatalf("request %d of the burst was refused", i+1)
		}
	}
	ok, wait := l.Allow("guess:p1", 5, time.Minute)
	if ok {
		t.Fatal("sixth request allowed")
	}
	if wait <= 0 || wait > 12*time.Second {
		t.Errorf("retry-after = %v, want (0, 12s]", wait)
	}

	// Another key is unaffected.
	if ok, _ := l.Allow("guess:p2", 5, time.Minute); !ok {
		t.Error("independent key was throttled")
	}

	// One token comes back every 12 seconds.
	now = now.Add(11 * time.Second)
	if ok, _ := l.Allow("guess:p1", 5, time.Minute); ok {
		t.Error("allowed before a token was refilled")
	}
	now = now.Add(2 * time.Second)
	if ok, _ := l.Allow("guess:p1", 5, time.Minute); !ok {
		t.Error("refused after a token was refilled")
	}

	// The bucket never holds more than its limit.
	now = now.Add(24 * time.Hour)
	allowed := 0
	for range 20 {
		if ok, _ := l.Allow("guess:p1", 5, time.Minute); ok {
			allowed++
		}
	}
	if allowed != 5 {
		t.Errorf("after a long pause %d requests were allowed, want 5", allowed)
	}
}

func TestDisabledAndUnlimited(t *testing.T) {
	off := New(false)
	for range 100 {
		if ok, _ := off.Allow("k", 1, time.Hour); !ok {
			t.Fatal("disabled limiter refused a request")
		}
	}
	on := New(true)
	for range 100 {
		if ok, _ := on.Allow("k", 0, time.Hour); !ok {
			t.Fatal("limit 0 means unlimited")
		}
	}
}

func TestStaleBucketsAreSwept(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	l := New(true)
	l.SetClock(func() time.Time { return now })
	for i := range 50 {
		l.Allow(fmt.Sprintf("ip:%d", i), 3, time.Minute)
	}
	if l.Size() != 50 {
		t.Fatalf("size = %d", l.Size())
	}
	now = now.Add(2 * time.Hour)
	l.Allow("ip:fresh", 3, time.Minute)
	if l.Size() != 1 {
		t.Errorf("size after sweep = %d, want 1", l.Size())
	}
}

func TestConcurrentUseNeverExceedsTheLimit(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	l := New(true)
	l.SetClock(func() time.Time { return now })
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 200 {
		wg.Go(func() {
			if ok, _ := l.Allow("global", 30, time.Minute); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 30 {
		t.Errorf("allowed = %d, want exactly 30", allowed)
	}
}
