package main

import (
	"sync"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestDispatcherPreservesOrderPerChat(t *testing.T) {
	d := newChatDispatcher()
	var (
		mu    sync.Mutex
		order []string
		wg    sync.WaitGroup
	)
	wg.Add(4)
	record := func(s string) func() {
		return func() {
			defer wg.Done()
			time.Sleep(5 * time.Millisecond) // widen the window for reordering
			mu.Lock()
			order = append(order, s)
			mu.Unlock()
		}
	}

	d.submit(1, record("chat1-first"))
	d.submit(1, record("chat1-second"))
	d.submit(2, record("chat2-first"))
	d.submit(1, record("chat1-third"))
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	// Everything from chat 1 must appear in submission order, in whatever
	// positions the interleaved chat 2 job took (different chats run in
	// parallel on purpose).
	var chat1 []string
	for _, s := range order {
		if len(s) > 4 && s[:4] == "chat" && s[4] == '1' {
			chat1 = append(chat1, s)
		}
	}
	want := []string{"chat1-first", "chat1-second", "chat1-third"}
	if len(chat1) != len(want) {
		t.Fatalf("chat1 jobs = %v", chat1)
	}
	for i := range want {
		if chat1[i] != want[i] {
			t.Fatalf("chat1 order = %v, want %v", chat1, want)
		}
	}
}

func TestDispatcherSurvivesPanic(t *testing.T) {
	d := newChatDispatcher()
	done := make(chan struct{})

	d.submit(1, func() { panic("boom") })
	d.submit(1, func() { close(done) })

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("queue stopped after a panicking job")
	}
}

func TestChatKey(t *testing.T) {
	msg := &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 42}}
	cases := []struct {
		name string
		u    tgbotapi.Update
		want int64
	}{
		{"message", tgbotapi.Update{Message: msg}, 42},
		{"edited", tgbotapi.Update{EditedMessage: msg}, 42},
		{"channel post", tgbotapi.Update{ChannelPost: msg}, 42},
		{
			"callback",
			tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{
				From:    &tgbotapi.User{ID: 7},
				Message: msg,
			}},
			42,
		},
		{
			"callback without message",
			tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{From: &tgbotapi.User{ID: 7}}},
			7,
		},
		{"unknown", tgbotapi.Update{}, 0},
	}

	for _, c := range cases {
		if got := chatKey(c.u); got != c.want {
			t.Errorf("%s: chatKey = %d, want %d", c.name, got, c.want)
		}
	}
}
