package main

import (
	"sync"
	"testing"
	"time"
)

func TestRetrievalLimiterSlidingWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newRetrievalLimiter()
	l.now = func() time.Time { return now }

	for i := 0; i < retrievalLimit; i++ {
		if ok, _ := l.allow(1); !ok {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}

	ok, wait := l.allow(1)
	if ok {
		t.Fatal("request over the limit should be refused")
	}
	if wait <= 0 || wait > retrievalWindow {
		t.Fatalf("wait = %s, want (0, %s]", wait, retrievalWindow)
	}

	// A different user is unaffected.
	if ok, _ := l.allow(2); !ok {
		t.Fatal("other users must not be limited by this one")
	}

	// After the window slides past the first hit, the user is allowed again.
	now = now.Add(retrievalWindow)
	if ok, _ := l.allow(1); !ok {
		t.Fatal("request should be allowed after the window slides")
	}
}

func TestRetrievalLimiterConcurrent(t *testing.T) {
	l := newRetrievalLimiter()
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0

	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := l.allow(7); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowed != retrievalLimit {
		t.Fatalf("allowed %d requests, want %d", allowed, retrievalLimit)
	}
}

func TestHumanWait(t *testing.T) {
	if got := humanWait(400 * time.Millisecond); got != "1 second" {
		t.Fatalf("humanWait(sub-second) = %q", got)
	}
	if got := humanWait(30 * time.Second); got != "30 seconds" {
		t.Fatalf("humanWait(30s) = %q", got)
	}
	if got := humanWait(61 * time.Second); got != "2 minutes" {
		t.Fatalf("humanWait(61s) = %q", got)
	}
}
