package main

import (
	"log"
	"runtime/debug"
	"sync"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// chatDispatcher serialises update handling per chat.
//
// Telegram delivers updates for one chat in order and the bot relies on that
// order: a file forwarded right before /done must be queued before the session
// is finalised, otherwise it is silently dropped. Different chats still run in
// parallel, so one admin's long /send cannot delay anyone else.
type chatDispatcher struct {
	mu     sync.Mutex
	queues map[int64]*chatQueue
}

type chatQueue struct {
	jobs    []func()
	running bool
}

func newChatDispatcher() *chatDispatcher {
	return &chatDispatcher{queues: make(map[int64]*chatQueue)}
}

// submit queues job for chatID, preserving submission order.
func (d *chatDispatcher) submit(chatID int64, job func()) {
	d.mu.Lock()
	q := d.queues[chatID]
	if q == nil {
		q = &chatQueue{}
		d.queues[chatID] = q
	}
	q.jobs = append(q.jobs, job)
	if q.running {
		d.mu.Unlock()
		return
	}
	q.running = true
	d.mu.Unlock()

	go d.run(chatID, q)
}

func (d *chatDispatcher) run(chatID int64, q *chatQueue) {
	for {
		d.mu.Lock()
		if len(q.jobs) == 0 {
			// Retire the queue atomically with the emptiness check: submit()
			// either sees this queue while it is still registered, or creates a
			// fresh one, so no job can be stranded.
			q.running = false
			delete(d.queues, chatID)
			d.mu.Unlock()
			return
		}
		job := q.jobs[0]
		q.jobs = q.jobs[1:]
		d.mu.Unlock()

		safeRun(job)
	}
}

// safeRun keeps one panicking handler from taking the whole bot down.
func safeRun(job func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in update handler: %v\n%s", r, debug.Stack())
		}
	}()
	job()
}

// chatKey returns the chat an update belongs to, used to serialise updates per
// conversation. Updates without a chat share a single bucket.
func chatKey(u tgbotapi.Update) int64 {
	switch {
	case u.CallbackQuery != nil:
		if u.CallbackQuery.Message != nil {
			return u.CallbackQuery.Message.Chat.ID
		}
		return u.CallbackQuery.From.ID
	case u.Message != nil:
		return u.Message.Chat.ID
	case u.EditedMessage != nil:
		return u.EditedMessage.Chat.ID
	case u.ChannelPost != nil:
		return u.ChannelPost.Chat.ID
	case u.EditedChannelPost != nil:
		return u.EditedChannelPost.Chat.ID
	}
	return 0
}
