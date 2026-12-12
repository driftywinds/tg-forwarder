package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestRetryableAPIErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"rate limited", &tgbotapi.Error{Code: 429}, true},
		{"server error", &tgbotapi.Error{Code: 502}, true},
		{"value server error", tgbotapi.Error{Code: 500}, true},
		{"bad request", &tgbotapi.Error{Code: 400}, false},
		{"forbidden", &tgbotapi.Error{Code: 403}, false},
		{"network", errors.New("connection reset"), true},
	}
	for _, c := range cases {
		if got := retryableAPIError(c.err); got != c.want {
			t.Errorf("%s: retryableAPIError = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRetryDelayHonoursRetryAfter(t *testing.T) {
	err := &tgbotapi.Error{Code: 429, ResponseParameters: tgbotapi.ResponseParameters{RetryAfter: 3}}
	if got := retryDelay(err, 1); got != 3*time.Second {
		t.Fatalf("retryDelay = %s, want 3s", got)
	}

	// Absurd retry_after values are capped so a chat queue cannot stall.
	huge := &tgbotapi.Error{Code: 429, ResponseParameters: tgbotapi.ResponseParameters{RetryAfter: 600}}
	if got := retryDelay(huge, 1); got != maxAPIDelay {
		t.Fatalf("retryDelay = %s, want %s", got, maxAPIDelay)
	}

	// Server/network errors back off exponentially, still capped.
	if got := retryDelay(errors.New("boom"), 1); got != 500*time.Millisecond {
		t.Fatalf("first backoff = %s, want 500ms", got)
	}
	if got := retryDelay(errors.New("boom"), 9); got != maxAPIDelay {
		t.Fatalf("capped backoff = %s, want %s", got, maxAPIDelay)
	}
}

func TestDeliveryFailureNoteNamesTheCause(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&tgbotapi.Error{Code: 400}, "no longer available"},
		{&tgbotapi.Error{Code: 403}, "no longer available"},
		{&tgbotapi.Error{Code: 429}, "slow down"},
		{&tgbotapi.Error{Code: 503}, "server error"},
		{errors.New("dial tcp: i/o timeout"), "network"},
		{&tgbotapi.Error{Code: 409}, "rejected"},
	}
	for _, c := range cases {
		got := deliveryFailureNote(c.err)
		if !strings.Contains(got, c.want) {
			t.Errorf("deliveryFailureNote(%v) = %q, want it to contain %q", c.err, got, c.want)
		}
	}
}
