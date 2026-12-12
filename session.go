package main

import (
	"sync"
	"time"
)

// summaryRef points at a "files queued" summary message so its inline keyboard
// can be stripped once the bundle is finalised or discarded.
type summaryRef struct {
	ChatID    int64
	MessageID int
}

// session holds the pending messages for one admin mid-recording.
type session struct {
	id            int64 // unique per /begin, used to bind the Done button
	messages      []BundleMessage
	summaries     []summaryRef
	debounceTimer *time.Timer
}

// SessionStore is a thread-safe map of adminID → active recording session.
type SessionStore struct {
	mu       sync.Mutex
	nextID   int64
	sessions map[int64]*session
	prompts  map[int64]time.Time
}

func NewSessionStore() *SessionStore {
	return &SessionStore{
		sessions: make(map[int64]*session),
		prompts:  make(map[int64]time.Time),
	}
}

func (s *SessionStore) Begin(adminID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, active := s.sessions[adminID]; active {
		return false // already recording
	}
	s.nextID++
	s.sessions[adminID] = &session{id: s.nextID}
	return true
}

// SessionID returns the id of the admin's active session, or 0 when none is
// active. Inline buttons carry the id they were created for, so a button left
// over from an earlier bundle can never act on a newer one.
func (s *SessionStore) SessionID(adminID int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[adminID]; ok {
		return sess.id
	}
	return 0
}

func (s *SessionStore) IsRecording(adminID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.sessions[adminID]
	return ok
}

// AppendAndDebounce appends msg to the session, resets the debounce timer to
// delay, and returns false if no session is active.
//
// The first file in a bulk forward starts a 1-second countdown. Every
// subsequent file that arrives before the countdown expires cancels it and
// starts a fresh one. Only when a full second passes with no new file does
// onFlush fire — receiving a sorted snapshot of everything collected so far.
//
// This means 20 files forwarded in rapid succession produce exactly one
// feedback message to the admin, not 20.
//
// onFlush is called from a background goroutine; it must not hold s.mu. It
// receives the id of the session the files belong to.
func (s *SessionStore) AppendAndDebounce(
	adminID int64,
	msg BundleMessage,
	delay time.Duration,
	onFlush func(sessionID int64, msgs []BundleMessage),
) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[adminID]
	if !ok {
		return false
	}

	sess.messages = append(sess.messages, msg)

	// Cancel any in-flight timer before starting a new one.
	if sess.debounceTimer != nil {
		sess.debounceTimer.Stop()
	}

	sess.debounceTimer = time.AfterFunc(delay, func() {
		// Take a sorted snapshot under the lock, then call onFlush outside it.
		s.mu.Lock()
		sess2, exists := s.sessions[adminID]
		if !exists {
			s.mu.Unlock()
			return
		}
		snapshot := make([]BundleMessage, len(sess2.messages))
		copy(snapshot, sess2.messages)
		sid := sess2.id
		sess2.debounceTimer = nil
		s.mu.Unlock()

		sortBundleMessages(snapshot)
		onFlush(sid, snapshot)
	})

	return true
}

// AddSummary remembers a summary message so its keyboard can be cleared later.
func (s *SessionStore) AddSummary(adminID, chatID int64, messageID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[adminID]; ok {
		sess.summaries = append(sess.summaries, summaryRef{ChatID: chatID, MessageID: messageID})
	}
}

// Summaries returns a copy of the summary refs for the active session.
func (s *SessionStore) Summaries(adminID int64) []summaryRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[adminID]
	if !ok {
		return nil
	}
	refs := make([]summaryRef, len(sess.summaries))
	copy(refs, sess.summaries)
	return refs
}

// Count returns how many messages are buffered in the current session.
func (s *SessionStore) Count(adminID int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[adminID]; ok {
		return len(sess.messages)
	}
	return 0
}

// End finalises and returns the session id and collected messages, then clears
// the session. Any pending debounce timer is stopped so it cannot fire after
// /done. Returns (0, nil) if no session was active.
func (s *SessionStore) End(adminID int64) (int64, []BundleMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[adminID]
	if !ok {
		return 0, nil
	}
	if sess.debounceTimer != nil {
		sess.debounceTimer.Stop()
	}
	msgs := sess.messages
	delete(s.sessions, adminID)
	return sess.id, msgs
}

// Restore puts messages back after a failed save, keeping the original session
// id so the Done button the admin already has keeps working. If a session was
// started in the meantime the messages are appended to it instead.
func (s *SessionStore) Restore(adminID, sessionID int64, msgs []BundleMessage) {
	if len(msgs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[adminID]; ok {
		sess.messages = append(sess.messages, msgs...)
		return
	}
	s.sessions[adminID] = &session{id: sessionID, messages: msgs}
}

// Cancel discards the session without saving. Any pending debounce timer is
// stopped.
func (s *SessionStore) Cancel(adminID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[adminID]
	if !ok {
		return false
	}
	if sess.debounceTimer != nil {
		sess.debounceTimer.Stop()
	}
	delete(s.sessions, adminID)
	return true
}

// PromptOnce reports whether the admin should be told to /begin now. Repeats
// inside window are suppressed so forwarding 20 files outside a bundle does not
// produce 20 identical replies.
func (s *SessionStore) PromptOnce(adminID int64, window time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if last, ok := s.prompts[adminID]; ok && now.Sub(last) < window {
		return false
	}
	s.prompts[adminID] = now
	return true
}
