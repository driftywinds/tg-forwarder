package main

import (
	"errors"
	"log"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// maxAPIAttempts is the total number of tries for a transient Telegram failure.
const maxAPIAttempts = 3

// maxAPIDelay caps how long a retry waits, so a huge retry_after from Telegram
// cannot stall a chat's queue for minutes.
const maxAPIDelay = 8 * time.Second

// apiDo runs fn and retries transient failures: Telegram 429 (honouring its
// retry_after), 5xx responses and network errors. Permanent failures (400, 403,
// …) are returned immediately so callers can report the real cause instead of
// blaming a deleted source message.
func (b *Bot) apiDo(what string, fn func() error) error {
	var err error
	for attempt := 1; attempt <= maxAPIAttempts; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		if !retryableAPIError(err) || attempt == maxAPIAttempts {
			return err
		}
		delay := retryDelay(err, attempt)
		log.Printf("%s failed (attempt %d/%d): %v — retrying in %s", what, attempt, maxAPIAttempts, err, delay)
		time.Sleep(delay)
	}
	return err
}

// retryableAPIError reports whether another attempt could plausibly succeed.
func retryableAPIError(err error) bool {
	apiErr, ok := asAPIError(err)
	if !ok {
		return true // network/timeout: one retry is cheap and often works
	}
	return apiErr.Code == 429 || apiErr.Code >= 500
}

// retryDelay returns how long to wait before the next attempt.
func retryDelay(err error, attempt int) time.Duration {
	if apiErr, ok := asAPIError(err); ok && apiErr.Code == 429 {
		if secs := apiErr.ResponseParameters.RetryAfter; secs > 0 {
			d := time.Duration(secs) * time.Second
			if d > maxAPIDelay {
				d = maxAPIDelay
			}
			return d
		}
	}
	d := time.Duration(1<<uint(attempt-1)) * 500 * time.Millisecond // 500ms, 1s, …
	if d > maxAPIDelay {
		d = maxAPIDelay
	}
	return d
}

// asAPIError unwraps a tgbotapi error, which the library returns both by value
// and by pointer depending on the code path.
func asAPIError(err error) (*tgbotapi.Error, bool) {
	var ptr *tgbotapi.Error
	if errors.As(err, &ptr) {
		return ptr, true
	}
	var val tgbotapi.Error
	if errors.As(err, &val) {
		return &val, true
	}
	return nil, false
}

// deliveryFailureNote explains a copy failure in terms the admin can act on.
func deliveryFailureNote(err error) string {
	apiErr, ok := asAPIError(err)
	switch {
	case !ok:
		return "a network or API problem occurred\\."
	case apiErr.Code == 429:
		return "Telegram asked us to slow down\\."
	case apiErr.Code == 400 || apiErr.Code == 403:
		return "the original message is no longer available\\."
	case apiErr.Code >= 500:
		return "Telegram had a server error\\."
	default:
		return "Telegram rejected the request\\."
	}
}
