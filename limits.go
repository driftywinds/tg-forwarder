package main

import (
	"strconv"
	"sync"
	"time"
)

const (
	// retrievalLimit is how many bundles one user may pull inside
	// retrievalWindow. A leaked code cannot be used to make the bot re-upload
	// files in a tight loop.
	retrievalLimit  = 8
	retrievalWindow = 10 * time.Minute
)

// retrievalLimiter is a small sliding-window counter keyed by Telegram user id.
type retrievalLimiter struct {
	mu   sync.Mutex
	now  func() time.Time
	hits map[int64][]time.Time
}

func newRetrievalLimiter() *retrievalLimiter {
	return &retrievalLimiter{now: time.Now, hits: make(map[int64][]time.Time)}
}

// allow records one retrieval for userID and reports whether it is within the
// limit. When refused it also returns how long the caller should wait.
func (l *retrievalLimiter) allow(userID int64) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-retrievalWindow)

	recent := make([]time.Time, 0, len(l.hits[userID])+1)
	for _, t := range l.hits[userID] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}

	if len(recent) >= retrievalLimit {
		l.hits[userID] = recent
		return false, recent[0].Add(retrievalWindow).Sub(now)
	}

	l.hits[userID] = append(recent, now)
	return true, 0
}

// humanWait renders a wait duration for a chat reply.
func humanWait(d time.Duration) string {
	if d < time.Second {
		d = time.Second
	}
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 60 {
		return pluralize(secs, "second")
	}
	mins := (secs + 59) / 60
	return pluralize(mins, "minute")
}

// pluralize formats "<n> <word><s>".
func pluralize(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
