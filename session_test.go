package main

import (
	"testing"
	"time"
)

func TestSessionLifecycle(t *testing.T) {
	s := NewSessionStore()

	if s.IsRecording(1) {
		t.Fatal("nothing should be recording yet")
	}
	if id := s.SessionID(1); id != 0 {
		t.Fatalf("SessionID without session = %d, want 0", id)
	}

	if !s.Begin(1) {
		t.Fatal("Begin should succeed")
	}
	if s.Begin(1) {
		t.Fatal("Begin should refuse a second concurrent bundle")
	}
	first := s.SessionID(1)
	if first == 0 {
		t.Fatal("expected a non-zero session id")
	}

	sessID, msgs := s.End(1)
	if sessID != first || msgs != nil {
		t.Fatalf("End = (%d, %v), want (%d, nil)", sessID, msgs, first)
	}
	if s.IsRecording(1) {
		t.Fatal("session should be gone after End")
	}

	if !s.Begin(1) {
		t.Fatal("Begin should succeed after End")
	}
	if s.SessionID(1) == first {
		t.Fatal("a new bundle must get a new session id")
	}
}

func TestSessionRestoreKeepsIDAndMessages(t *testing.T) {
	s := NewSessionStore()
	s.Begin(9)
	sid := s.SessionID(9)

	_, _ = s.End(9)
	msgs := []BundleMessage{{FileName: "a.mkv"}, {FileName: "b.mkv"}}
	s.Restore(9, sid, msgs)

	if got := s.SessionID(9); got != sid {
		t.Fatalf("restored session id = %d, want %d", got, sid)
	}
	if got := s.Count(9); got != 2 {
		t.Fatalf("restored count = %d, want 2", got)
	}

	// A second restore while a session exists must append, not replace.
	s.Restore(9, sid, []BundleMessage{{FileName: "c.mkv"}})
	if got := s.Count(9); got != 3 {
		t.Fatalf("appended count = %d, want 3", got)
	}
}

func TestDebounceFiresOnceWithSessionID(t *testing.T) {
	s := NewSessionStore()
	s.Begin(1)
	want := s.SessionID(1)

	got := make(chan int64, 4)
	for i := 0; i < 3; i++ {
		s.AppendAndDebounce(1, BundleMessage{FileName: "file.mkv"}, 30*time.Millisecond,
			func(sid int64, msgs []BundleMessage) { got <- sid })
	}

	select {
	case sid := <-got:
		if sid != want {
			t.Fatalf("flush sid = %d, want %d", sid, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("debounce callback never fired")
	}

	select {
	case <-got:
		t.Fatal("debounce fired more than once")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestDebounceStopsAfterEndOrCancel(t *testing.T) {
	for _, finish := range []string{"end", "cancel"} {
		s := NewSessionStore()
		s.Begin(1)
		fired := make(chan struct{}, 1)
		s.AppendAndDebounce(1, BundleMessage{FileName: "a.mkv"}, 40*time.Millisecond,
			func(int64, []BundleMessage) { fired <- struct{}{} })

		if finish == "end" {
			s.End(1)
		} else {
			s.Cancel(1)
		}

		select {
		case <-fired:
			t.Fatalf("summary fired after %s", finish)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func TestSummariesAreCopied(t *testing.T) {
	s := NewSessionStore()
	s.Begin(1)
	s.AddSummary(1, 100, 5)
	s.AddSummary(1, 100, 6)

	refs := s.Summaries(1)
	if len(refs) != 2 {
		t.Fatalf("summaries = %d, want 2", len(refs))
	}
	refs[0].MessageID = 999 // mutating the copy must not affect the session
	if again := s.Summaries(1); again[0].MessageID != 5 {
		t.Fatalf("session summaries were mutated: %+v", again)
	}
}

func TestPromptOnceThrottles(t *testing.T) {
	s := NewSessionStore()
	if !s.PromptOnce(1, time.Hour) {
		t.Fatal("first prompt should be allowed")
	}
	if s.PromptOnce(1, time.Hour) {
		t.Fatal("second prompt inside the window should be suppressed")
	}
	if !s.PromptOnce(2, time.Hour) {
		t.Fatal("throttling must be per user")
	}
	// A zero window never throttles.
	if !s.PromptOnce(1, 0) {
		t.Fatal("zero window should always allow")
	}
}
