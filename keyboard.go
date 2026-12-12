package main

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Callback data prefixes. Every button that acts on a session carries the
// session id and every list button carries the page, so a stale button can
// never act on the wrong bundle or jump the admin to an unrelated page.
const (
	cbDonePrefix   = "done:"
	cbCancelPrefix = "cancel:"
)

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

func fileTypeEmoji(ft string) string {
	switch ft {
	case "photo":
		return "🖼"
	case "video":
		return "🎬"
	case "audio":
		return "🎵"
	case "voice":
		return "🎤"
	case "video_note":
		return "📹"
	case "animation":
		return "🎞"
	case "sticker":
		return "🎭"
	default:
		return "📄"
	}
}

// BuildListKeyboard builds the paginated inline keyboard for /listfiles.
// Each row opens the bundle's detail view; destructive actions are one level
// down, behind a confirmation.
func BuildListKeyboard(bundles []*Bundle, page, totalPages int) tgbotapi.InlineKeyboardMarkup {
	var rows [][]tgbotapi.InlineKeyboardButton

	for _, bun := range bundles {
		date := bun.CreatedAt.Format("02 Jan 06")
		files := fmt.Sprintf("%d file%s", bun.FileCount, pluralS(bun.FileCount))
		label := fmt.Sprintf("📦  %s  ·  %s  ·  %s", bun.Code, files, date)
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(label, fmt.Sprintf("view:%d:%s", page, bun.Code)),
		))
	}

	// Navigation row
	nav := []tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardButtonData(
			fmt.Sprintf("  %d / %d  ", page+1, totalPages), "noop",
		),
	}
	if page > 0 {
		nav = append([]tgbotapi.InlineKeyboardButton{
			tgbotapi.NewInlineKeyboardButtonData("◀ Prev", fmt.Sprintf("page:%d", page-1)),
		}, nav...)
	}
	if page < totalPages-1 {
		nav = append(nav,
			tgbotapi.NewInlineKeyboardButtonData("Next ▶", fmt.Sprintf("page:%d", page+1)),
		)
	}
	rows = append(rows, nav)

	// Bulk row
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("🗑 Delete This Page", fmt.Sprintf("delpage:%d", page)),
		tgbotapi.NewInlineKeyboardButtonData("💣 Delete ALL", "delall"),
		tgbotapi.NewInlineKeyboardButtonData("✖ Close", "close"),
	))

	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

// BuildBundleViewKeyboard is shown under a bundle's detail view.
func BuildBundleViewKeyboard(page int, code string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🗑 Delete bundle", fmt.Sprintf("del:%d:%s", page, code)),
			tgbotapi.NewInlineKeyboardButtonData("◀ Back", fmt.Sprintf("page:%d", page)),
		),
	)
}

// BuildSessionKeyboard is attached to /begin replies: finish or discard the
// bundle without typing a command.
func BuildSessionKeyboard(sessionID int64) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Done", fmt.Sprintf("%s%d", cbDonePrefix, sessionID)),
			tgbotapi.NewInlineKeyboardButtonData("🗑 Cancel", fmt.Sprintf("%s%d", cbCancelPrefix, sessionID)),
		),
	)
}

// BuildSummaryKeyboard is attached to the queued-files summary so the admin can
// save or discard the bundle with one tap instead of typing /done or /cancel.
func BuildSummaryKeyboard(sessionID int64) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Done — save bundle", fmt.Sprintf("%s%d", cbDonePrefix, sessionID)),
			tgbotapi.NewInlineKeyboardButtonData("🗑 Cancel", fmt.Sprintf("%s%d", cbCancelPrefix, sessionID)),
		),
	)
}

// copyKeyboard and friends model the Bot API 7.11 copy_text button, which
// tgbotapi v5 does not know about. MessageConfig.ReplyMarkup is an interface{},
// so the struct is serialised as-is.
type copyKeyboard struct {
	InlineKeyboard [][]copyButton `json:"inline_keyboard"`
}

type copyButton struct {
	Text     string        `json:"text"`
	CopyText *copyTextData `json:"copy_text,omitempty"`
}

type copyTextData struct {
	Text string `json:"text"`
}

// buildCopyCodeKeyboard gives the saved-bundle message a one-tap "copy code"
// button instead of relying on the admin selecting the text by hand.
func buildCopyCodeKeyboard(code string) copyKeyboard {
	return copyKeyboard{InlineKeyboard: [][]copyButton{{
		{Text: "📋 Copy code", CopyText: &copyTextData{Text: code}},
	}}}
}

func BuildConfirmDeleteOne(page int, code string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Yes, delete", fmt.Sprintf("delok:%d:%s", page, code)),
			tgbotapi.NewInlineKeyboardButtonData("❌ Cancel", fmt.Sprintf("page:%d", page)),
		),
	)
}

func BuildConfirmDeletePage(page int) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Delete this page", fmt.Sprintf("delpageok:%d", page)),
			tgbotapi.NewInlineKeyboardButtonData("❌ Cancel", fmt.Sprintf("page:%d", page)),
		),
	)
}

func BuildConfirmDeleteAll() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("💣 Yes, wipe everything", "delallok"),
			tgbotapi.NewInlineKeyboardButtonData("❌ Cancel", "page:0"),
		),
	)
}

func ListMessageText(total, page, pageSize int) string {
	if total == 0 {
		return "📂 *Bundle Store* — no bundles stored yet\\."
	}
	start := page*pageSize + 1
	end := (page + 1) * pageSize
	if end > total {
		end = total
	}
	totalPages := (total + pageSize - 1) / pageSize
	return fmt.Sprintf(
		"📂 *Bundle Store* — %d bundle%s\n"+
			"_Page %d of %d · showing %d–%d · tap a row for details_",
		total, pluralS(total),
		page+1, totalPages,
		start, end,
	)
}

// BundleViewText renders the detail view for one bundle: metadata plus the
// stored file names, so codes can be told apart before deleting anything.
func BundleViewText(bun *Bundle, msgs []BundleMessage) string {
	const maxNames = 20

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(
		"📦 `%s`\n*%d* file%s\n",
		escMD(bun.Code), bun.FileCount, pluralS(bun.FileCount),
	))
	sb.WriteString(fmt.Sprintf(
		"_Created %s_\n",
		escMD(bun.CreatedAt.UTC().Format("02 Jan 2006, 15:04 UTC")),
	))
	if !bun.LastAccessed.IsZero() {
		sb.WriteString(fmt.Sprintf(
			"_Last used %s_\n",
			escMD(bun.LastAccessed.UTC().Format("02 Jan 2006, 15:04 UTC")),
		))
	}

	sb.WriteString("\n")
	for i, m := range msgs {
		if i == maxNames {
			more := len(msgs) - maxNames
			sb.WriteString(fmt.Sprintf("_… and %d more file%s_\n", more, pluralS(more)))
			break
		}
		sb.WriteString(fmt.Sprintf("%d\\. `%s`\n", i+1, escMD(truncate(m.FileName, 45))))
	}
	return sb.String()
}

// SavedBundleText is the confirmation shown after a bundle is stored.
func SavedBundleText(code string, files int, botUsername string) string {
	return fmt.Sprintf(
		"✅ *Bundle saved\\!*\n\n"+
			"Code: `%s`\n"+
			"Files: *%d*\n\n"+
			"Share this code or link:\n"+
			"`/send %s`\n"+
			"🔗 `https://t\\.me/%s?start=%s`",
		code, files, code,
		escMD(botUsername), code,
	)
}

func StatsText(total int, newest, oldest *Bundle) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📊 *Storage Stats*\n\nTotal bundles: *%d*\n", total))
	if newest != nil {
		sb.WriteString(fmt.Sprintf(
			"Newest: `%s` \\(%d file%s, %s\\)\n",
			newest.Code, newest.FileCount, pluralS(newest.FileCount),
			escMD(newest.CreatedAt.UTC().Format("02 Jan 2006, 15:04 UTC")),
		))
	}
	if oldest != nil && oldest.Code != newest.Code {
		sb.WriteString(fmt.Sprintf(
			"Oldest: `%s` \\(%d file%s, %s\\)\n",
			oldest.Code, oldest.FileCount, pluralS(oldest.FileCount),
			escMD(oldest.CreatedAt.UTC().Format("02 Jan 2006, 15:04 UTC")),
		))
	}
	return sb.String()
}

// packLines groups rendered lines into message-sized chunks. Telegram rejects
// messages longer than 4096 characters, and a 200-file summary would otherwise
// fail to send at all.
func packLines(lines []string, maxLen int) []string {
	var (
		chunks []string
		cur    strings.Builder
	)
	for _, ln := range lines {
		if cur.Len() > 0 && cur.Len()+len(ln) > maxLen {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		cur.WriteString(ln)
	}
	if cur.Len() > 0 || len(chunks) == 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

func escMD(s string) string {
	replacer := strings.NewReplacer(
		"\\", "\\\\",
		"_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]",
		"(", "\\(", ")", "\\)", "~", "\\~", "`", "\\`",
		">", "\\>", "#", "\\#", "+", "\\+", "-", "\\-",
		"=", "\\=", "|", "\\|", "{", "\\{", "}", "\\}",
		".", "\\.", "!", "\\!",
	)
	return replacer.Replace(s)
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
