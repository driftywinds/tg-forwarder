package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func timeForTest() time.Time {
	return time.Date(2026, 3, 3, 12, 0, 0, 0, time.UTC)
}

func TestSummaryKeyboardCarriesSessionID(t *testing.T) {
	kb := BuildSummaryKeyboard(17)
	if len(kb.InlineKeyboard) != 1 || len(kb.InlineKeyboard[0]) != 2 {
		t.Fatalf("unexpected keyboard shape: %+v", kb)
	}
	done := kb.InlineKeyboard[0][0]
	cancel := kb.InlineKeyboard[0][1]
	if done.CallbackData == nil || *done.CallbackData != "done:17" {
		t.Fatalf("done data = %v", done.CallbackData)
	}
	if cancel.CallbackData == nil || *cancel.CallbackData != "cancel:17" {
		t.Fatalf("cancel data = %v", cancel.CallbackData)
	}
}

func TestListKeyboardRowsOpenTheDetailView(t *testing.T) {
	bundles := []*Bundle{
		{Code: "abc123456", FileCount: 3, CreatedAt: timeForTest()},
	}
	kb := BuildListKeyboard(bundles, 2, 5)

	row := kb.InlineKeyboard[0][0]
	if row.CallbackData == nil || *row.CallbackData != "view:2:abc123456" {
		t.Fatalf("row data = %v, want view:2:abc123456", row.CallbackData)
	}
	if !strings.Contains(row.Text, "abc123456") || !strings.Contains(row.Text, "3 files") {
		t.Fatalf("row label missing details: %q", row.Text)
	}

	// The detail view leads to a delete confirmation and back to the page.
	view := BuildBundleViewKeyboard(2, "abc123456")
	if got := *view.InlineKeyboard[0][0].CallbackData; got != "del:2:abc123456" {
		t.Fatalf("delete data = %q", got)
	}
	if got := *view.InlineKeyboard[0][1].CallbackData; got != "page:2" {
		t.Fatalf("back data = %q", got)
	}

	confirm := BuildConfirmDeleteOne(2, "abc123456")
	if got := *confirm.InlineKeyboard[0][0].CallbackData; got != "delok:2:abc123456" {
		t.Fatalf("confirm data = %q", got)
	}
}

func TestCancelButtonsReturnToThePage(t *testing.T) {
	one := BuildConfirmDeleteOne(3, "abc123456")
	if got := *one.InlineKeyboard[0][1].CallbackData; got != "page:3" {
		t.Fatalf("delete-one cancel = %q, want page:3", got)
	}
	page := BuildConfirmDeletePage(3)
	if got := *page.InlineKeyboard[0][1].CallbackData; got != "page:3" {
		t.Fatalf("delete-page cancel = %q, want page:3", got)
	}
	all := BuildConfirmDeleteAll()
	if got := *all.InlineKeyboard[0][1].CallbackData; got != "page:0" {
		t.Fatalf("delete-all cancel = %q, want page:0", got)
	}
}

func TestCopyCodeKeyboardJSON(t *testing.T) {
	raw, err := json.Marshal(buildCopyCodeKeyboard("abc123456"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"copy_text":{"text":"abc123456"}`) {
		t.Fatalf("missing copy_text payload: %s", raw)
	}
}

func TestPackLinesSplitsUnderLimit(t *testing.T) {
	lines := []string{
		strings.Repeat("a", 100) + "\n",
		strings.Repeat("b", 100) + "\n",
		strings.Repeat("c", 100) + "\n",
	}
	chunks := packLines(lines, 250)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	for i, c := range chunks {
		if len(c) > 250 {
			t.Fatalf("chunk %d too long: %d", i, len(c))
		}
	}
	if strings.Count(strings.Join(chunks, ""), "\n") != 3 {
		t.Fatal("packing lost or duplicated lines")
	}
}

func TestPackLinesHandlesEmptyAndOversized(t *testing.T) {
	if chunks := packLines(nil, 100); len(chunks) != 1 || chunks[0] != "" {
		t.Fatalf("empty input chunks = %+v", chunks)
	}
	big := []string{strings.Repeat("x", 500) + "\n"}
	chunks := packLines(big, 100)
	if len(chunks) != 1 || chunks[0] != big[0] {
		t.Fatalf("oversized single line chunks = %+v", chunks)
	}
}

func TestTruncateCountsRunes(t *testing.T) {
	if got := truncate("héllo", 4); got != "hél…" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncate("abc", 5); got != "abc" {
		t.Fatalf("short string changed: %q", got)
	}
}

func TestBundleViewTextShowsFilesAndMetadata(t *testing.T) {
	bun := &Bundle{
		Code:      "abc123456",
		FileCount: 2,
		CreatedAt: timeForTest(),
	}
	msgs := []BundleMessage{
		{FileName: "S01E01.mkv", FileType: "document"},
		{FileName: "photo_2.jpg", FileType: "photo"},
	}
	text := BundleViewText(bun, msgs)

	// Names are rendered inside MarkdownV2 code spans, so dots and underscores
	// arrive escaped: check the escaped forms that Telegram actually receives.
	for _, want := range []string{"abc123456", "*2* files", "S01E01\\.mkv", "photo\\_2\\.jpg", "Created"} {
		if !strings.Contains(text, want) {
			t.Errorf("view text missing %q:\n%s", want, text)
		}
	}
}

func TestBundleViewTextCapsLongLists(t *testing.T) {
	var msgs []BundleMessage
	for i := 0; i < 30; i++ {
		msgs = append(msgs, BundleMessage{FileName: "file", FileType: "document"})
	}
	bun := &Bundle{Code: "abc123456", FileCount: len(msgs), CreatedAt: timeForTest()}
	text := BundleViewText(bun, msgs)

	if !strings.Contains(text, "and 10 more files") {
		t.Fatalf("long list not capped:\n%s", text)
	}
	if len(text) > 4096 {
		t.Fatalf("view text too long for Telegram: %d", len(text))
	}
}

func TestSavedBundleTextEscapesBotUsername(t *testing.T) {
	text := SavedBundleText("abc123456", 2, "my_bot")
	if !strings.Contains(text, "https://t\\.me/my\\_bot?start=abc123456") {
		t.Fatalf("deep link not escaped:\n%s", text)
	}
}

func TestStatsTextSingleBundle(t *testing.T) {
	at := timeForTest()
	text := StatsText(1,
		&Bundle{Code: "abc123456", FileCount: 1, CreatedAt: at},
		&Bundle{Code: "abc123456", FileCount: 1, CreatedAt: at},
	)
	if strings.Contains(text, "Oldest") {
		t.Fatalf("single bundle should not repeat itself:\n%s", text)
	}
}

func TestBuildListKeyboardPaginates(t *testing.T) {
	bundles := []*Bundle{{Code: "abc123456", FileCount: 1, CreatedAt: timeForTest()}}

	first := BuildListKeyboard(bundles, 0, 3)
	if got := *first.InlineKeyboard[1][0].CallbackData; got != "noop" {
		t.Fatalf("first page nav starts with %q, want noop", got)
	}
	if got := *first.InlineKeyboard[1][1].CallbackData; got != "page:1" {
		t.Fatalf("first page next = %q", got)
	}

	last := BuildListKeyboard(bundles, 2, 3)
	prev := last.InlineKeyboard[1][0]
	if got := *prev.CallbackData; got != "page:1" {
		t.Fatalf("last page prev = %q", got)
	}
	if !strings.Contains(prev.Text, "Prev") {
		t.Fatalf("prev label = %q", prev.Text)
	}
	if len(last.InlineKeyboard[1]) != 2 { // prev + counter, no next
		t.Fatalf("last page nav = %+v", last.InlineKeyboard[1])
	}
}
