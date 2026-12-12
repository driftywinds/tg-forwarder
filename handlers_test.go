package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestNormalizeCode(t *testing.T) {
	cases := map[string]string{
		"abc123456":                            "abc123456",
		"  ABC123456  ":                        "abc123456",
		"@abc123456":                           "abc123456",
		"/send abc123456":                      "abc123456",
		"https://t.me/mybot?start=abc123456":   "abc123456",
		"https://t.me/mybot?start=abc123456&x": "abc123456",
		"":                                     "",
		"/send":                                "send",
	}
	for in, want := range cases {
		if got := normalizeCode(in); got != want {
			t.Errorf("normalizeCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidCode(t *testing.T) {
	cases := map[string]bool{
		"abc123456":  true,
		"ABC123456":  false, // must be normalised first
		"abc12345":   false, // too short
		"abc1234567": false,
		"abc-23456":  false,
		"abc 23456":  false,
		"":           false,
	}
	for in, want := range cases {
		if got := validCode(in); got != want {
			t.Errorf("validCode(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestIndexFileName(t *testing.T) {
	cases := []struct {
		name  string
		index int
		want  string
	}{
		{"photo.jpg", 1, "photo_1.jpg"},
		{"video_note.mp4", 12, "video_note_12.mp4"},
		{"sticker", 3, "sticker_3"},
		{"a.b.c.gif", 2, "a.b.c_2.gif"},
	}
	for _, c := range cases {
		if got := indexFileName(c.name, c.index); got != c.want {
			t.Errorf("indexFileName(%q, %d) = %q, want %q", c.name, c.index, got, c.want)
		}
	}
}

func TestExtractFileInfo(t *testing.T) {
	cases := []struct {
		name        string
		msg         *tgbotapi.Message
		wantName    string
		wantType    string
		placeholder bool
	}{
		{
			"document with name",
			&tgbotapi.Message{Document: &tgbotapi.Document{FileName: "Show.S01E02.mkv"}},
			"Show.S01E02.mkv", "document", false,
		},
		{
			"document without name",
			&tgbotapi.Message{Document: &tgbotapi.Document{}},
			"document", "document", true,
		},
		{
			"photo",
			&tgbotapi.Message{Photo: []tgbotapi.PhotoSize{{Width: 100}}},
			"photo.jpg", "photo", true,
		},
		{
			"video without name",
			&tgbotapi.Message{Video: &tgbotapi.Video{}},
			"video.mp4", "video", true,
		},
		{
			"sticker",
			&tgbotapi.Message{Sticker: &tgbotapi.Sticker{}},
			"sticker", "sticker", true,
		},
	}
	for _, c := range cases {
		name, typ, ph := extractFileInfo(c.msg)
		if name != c.wantName || typ != c.wantType || ph != c.placeholder {
			t.Errorf("%s: got (%q, %q, %v), want (%q, %q, %v)",
				c.name, name, typ, ph, c.wantName, c.wantType, c.placeholder)
		}
	}
}

func TestHasFile(t *testing.T) {
	if hasFile(&tgbotapi.Message{Text: "hello"}) {
		t.Fatal("text message must not count as a file")
	}
	if !hasFile(&tgbotapi.Message{Document: &tgbotapi.Document{}}) {
		t.Fatal("document should count as a file")
	}
	if !hasFile(&tgbotapi.Message{Photo: []tgbotapi.PhotoSize{{}}}) {
		t.Fatal("photo should count as a file")
	}
}

func TestParsePageCode(t *testing.T) {
	page, code, ok := parsePageCode("delok:2:abc123456", "delok:")
	if !ok || page != 2 || code != "abc123456" {
		t.Fatalf("parsePageCode = (%d, %q, %v)", page, code, ok)
	}
	if _, _, ok := parsePageCode("delok:abc123456", "delok:"); ok {
		t.Fatal("missing page should not parse")
	}
	if _, _, ok := parsePageCode("delok:x:abc123456", "delok:"); ok {
		t.Fatal("non-numeric page should not parse")
	}
	if got := parseTrailingInt("page:7", "page:"); got != 7 {
		t.Fatalf("parseTrailingInt = %d", got)
	}
	if got := parseTrailingInt("page:oops", "page:"); got != 0 {
		t.Fatalf("parseTrailingInt on garbage = %d", got)
	}
}

func testBot(t *testing.T) *Bot {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Bot{
		api:        &tgbotapi.BotAPI{Self: tgbotapi.User{UserName: "testbot"}},
		db:         db,
		cfg:        &Config{PageSize: 8},
		sessions:   NewSessionStore(),
		retrievals: newRetrievalLimiter(),
	}
}

func TestFinalizeBundleWithoutSession(t *testing.T) {
	b := testBot(t)
	text, code, saved := b.finalizeBundle(42)
	if saved || code != "" || text == "" {
		t.Fatalf("got (%q, %q, %v), want a warning", text, code, saved)
	}
}

func TestFinalizeBundleEmptySession(t *testing.T) {
	b := testBot(t)
	b.sessions.Begin(7)
	_, code, saved := b.finalizeBundle(7)
	if saved || code != "" {
		t.Fatal("empty bundle must not be saved")
	}
	if b.sessions.IsRecording(7) {
		t.Fatal("an empty session is discarded")
	}
}

func TestFinalizeBundleSuccess(t *testing.T) {
	b := testBot(t)
	b.sessions.Begin(3)
	b.sessions.AppendAndDebounce(3,
		BundleMessage{ChatID: 3, MessageID: 11, FileName: "S01E02.mkv", FileType: "document"},
		time.Hour, func(int64, []BundleMessage) {})
	b.sessions.AppendAndDebounce(3,
		BundleMessage{ChatID: 3, MessageID: 12, FileName: "S01E01.mkv", FileType: "document"},
		time.Hour, func(int64, []BundleMessage) {})

	text, code, saved := b.finalizeBundle(3)
	if !saved || len(code) != codeLength {
		t.Fatalf("save failed: text=%q code=%q saved=%v", text, code, saved)
	}
	if !strings.Contains(text, code) {
		t.Fatalf("reply does not mention the code: %q", text)
	}
	if b.sessions.IsRecording(3) {
		t.Fatal("session should be closed after saving")
	}
	if got := b.sessions.SessionID(3); got != 0 {
		t.Fatalf("session id after save = %d, want 0", got)
	}

	msgs, err := b.db.GetBundle(code)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].FileName != "S01E01.mkv" {
		t.Fatalf("files not sorted on save: %+v", msgs)
	}
}

func TestFinalizeBundleRestoresSessionWhenSaveFails(t *testing.T) {
	b := testBot(t)
	b.sessions.Begin(5)
	sid := b.sessions.SessionID(5)
	b.sessions.AppendAndDebounce(5,
		BundleMessage{ChatID: 5, MessageID: 21, FileName: "a.mkv", FileType: "document"},
		time.Hour, func(int64, []BundleMessage) {})

	// Make the write fail the way a locked/broken database would.
	if err := b.db.Close(); err != nil {
		t.Fatal(err)
	}

	text, code, saved := b.finalizeBundle(5)
	if saved || code != "" {
		t.Fatalf("save should have failed: %q %q", text, code)
	}
	if !strings.Contains(text, "still queued") {
		t.Fatalf("failure reply does not explain recovery: %q", text)
	}
	if !b.sessions.IsRecording(5) {
		t.Fatal("queued files were lost with the failed save")
	}
	if got := b.sessions.SessionID(5); got != sid {
		t.Fatalf("restored session id = %d, want %d (old button must keep working)", got, sid)
	}
	if got := b.sessions.Count(5); got != 1 {
		t.Fatalf("restored count = %d, want 1", got)
	}
}
