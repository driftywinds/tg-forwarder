package main

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type Bot struct {
	api        *tgbotapi.BotAPI
	db         *DB
	cfg        *Config
	sessions   *SessionStore
	retrievals *retrievalLimiter
}

func NewBot(api *tgbotapi.BotAPI, db *DB, cfg *Config) *Bot {
	return &Bot{
		api:        api,
		db:         db,
		cfg:        cfg,
		sessions:   NewSessionStore(),
		retrievals: newRetrievalLimiter(),
	}
}

// ── Dispatch ──────────────────────────────────────────────────────────────────

func (b *Bot) HandleUpdate(u tgbotapi.Update) {
	switch {
	case u.CallbackQuery != nil:
		b.handleCallback(u.CallbackQuery)
	case u.Message != nil:
		b.handleMessage(u.Message)
	}
}

// ── Message handler ───────────────────────────────────────────────────────────

func (b *Bot) handleMessage(m *tgbotapi.Message) {
	if m.From == nil {
		// Service messages and other sender-less updates cannot be acted on.
		return
	}
	uid := m.From.ID

	if m.IsCommand() {
		switch m.Command() {
		case "start", "help":
			b.cmdHelp(m)
		case "send":
			b.cmdSend(m)
		case "begin":
			if b.requireAdmin(m) {
				b.cmdBegin(m)
			}
		case "done":
			if b.requireAdmin(m) {
				b.cmdDone(m)
			}
		case "cancel":
			if b.requireAdmin(m) {
				b.cmdCancel(m)
			}
		case "listfiles":
			if b.requireAdmin(m) {
				b.cmdListFiles(m, 0)
			}
		case "delete":
			if b.requireAdmin(m) {
				b.cmdDelete(m)
			}
		case "stats":
			if b.requireAdmin(m) {
				b.cmdStats(m)
			}
		default:
			if b.cfg.IsAdmin(uid) {
				b.reply(m, "Unknown command\\. Use /help\\.")
			}
		}
		return
	}

	// File received from admin
	if b.cfg.IsAdmin(uid) && hasFile(m) {
		b.handleFileFromAdmin(m)
		return
	}
}

// ── /help ─────────────────────────────────────────────────────────────────────

func (b *Bot) cmdHelp(m *tgbotapi.Message) {
	// Deep link: /start <code> → deliver files directly
	if arg := strings.TrimSpace(m.CommandArguments()); arg != "" {
		b.cmdSend(m)
		return
	}

	if b.cfg.IsAdmin(m.From.ID) {
		b.reply(m,
			"*FileStore Bot — Admin*\n\n"+
				"*Creating a bundle*\n"+
				"`/begin` — start a new bundle\n"+
				"_Send as many files as you want_\n"+
				"Tap ✅ Done \\(or send `/done`\\) — save and get a code\n"+
				"Tap 🗑 Cancel \\(or send `/cancel`\\) — discard\n\n"+
				"*Managing files*\n"+
				"`/listfiles` — browse, inspect & delete bundles\n"+
				"`/delete <code> [code …]` — delete by code\\(s\\)\n"+
				"`/stats` — storage summary\n\n"+
				"*Retrieving*\n"+
				"`/send <code>` — retrieve a bundle by code",
		)
	} else {
		b.reply(m,
			"*FileStore Bot*\n\n"+
				"Use `/send <code>` to retrieve files\\.\n"+
				"Example: `/send abcd56789`",
		)
	}
}

// ── /begin ────────────────────────────────────────────────────────────────────

func (b *Bot) cmdBegin(m *tgbotapi.Message) {
	if !b.sessions.Begin(m.From.ID) {
		count := b.sessions.Count(m.From.ID)
		sid := b.sessions.SessionID(m.From.ID)
		if id := b.replyWithKeyboard(m, fmt.Sprintf(
			"⚠️ You already have an active bundle with *%d* file%s queued\\.\n"+
				"Send more files, tap ✅ Done to save, or 🗑 Cancel to discard\\.",
			count, pluralS(count),
		), BuildSessionKeyboard(sid)); id != 0 {
			b.sessions.AddSummary(m.From.ID, m.Chat.ID, id)
		}
		return
	}
	sid := b.sessions.SessionID(m.From.ID)
	if id := b.replyWithKeyboard(m,
		"📦 *Bundle started\\!*\n\n"+
			"Send me all the files for this bundle now\\.\n"+
			"When you're done, tap ✅ Done — or send `/done`\\.\n"+
			"Tap 🗑 Cancel to discard without saving\\.",
		BuildSessionKeyboard(sid),
	); id != 0 {
		// Registered like a summary so the buttons are stripped once the
		// bundle is saved or discarded.
		b.sessions.AddSummary(m.From.ID, m.Chat.ID, id)
	}
}

// ── /done ─────────────────────────────────────────────────────────────────────

func (b *Bot) cmdDone(m *tgbotapi.Message) {
	text, code, _ := b.finalizeBundle(m.From.ID)
	if code != "" {
		b.sendText(m.Chat.ID, text, buildCopyCodeKeyboard(code))
		return
	}
	b.reply(m, text)
}

// finalizeBundle ends the admin's session, sorts and saves the queued files and
// returns the reply to show, the new code (empty when nothing was saved) and
// whether the save succeeded. It is shared by /done and the ✅ Done button so
// both paths behave identically.
func (b *Bot) finalizeBundle(uid int64) (text, code string, saved bool) {
	refs := b.sessions.Summaries(uid)
	sid, msgs := b.sessions.End(uid)

	switch {
	case msgs == nil:
		return "⚠️ No active bundle\\. Start one with `/begin`\\.", "", false
	case len(msgs) == 0:
		b.clearSummaryKeyboards(refs)
		return "⚠️ Bundle is empty — you didn't send any files\\. Use `/begin` to start again\\.", "", false
	}

	// Sort files alphabetically / numerically before persisting so that
	// users always receive them in a predictable order regardless of the
	// sequence Telegram forwarded them in. Old bundles already in the DB
	// are not affected — their position values remain unchanged.
	sortBundleMessages(msgs)

	code, err := b.db.InsertBundle(msgs)
	if err != nil {
		log.Printf("InsertBundle error: %v (restored %d queued files)", err, len(msgs))
		// Never lose the admin's upload: put the files back so the same Done
		// button (or /done) can simply be tapped again.
		b.sessions.Restore(uid, sid, msgs)
		return fmt.Sprintf(
			"⚠️ Could not save *%d* file%s — the database rejected the write\\.\n"+
				"Your files are still queued: tap ✅ Done to retry, or /cancel to discard\\.",
			len(msgs), pluralS(len(msgs)),
		), "", false
	}

	b.clearSummaryKeyboards(refs)
	return SavedBundleText(code, len(msgs), b.api.Self.UserName), code, true
}

// ── /cancel ───────────────────────────────────────────────────────────────────

func (b *Bot) cmdCancel(m *tgbotapi.Message) {
	refs := b.sessions.Summaries(m.From.ID)
	if !b.sessions.Cancel(m.From.ID) {
		b.reply(m, "No active bundle to cancel\\.")
		return
	}
	b.clearSummaryKeyboards(refs)
	b.reply(m, "🗑 Bundle discarded\\.")
}

// ── File received from admin ──────────────────────────────────────────────────

func (b *Bot) handleFileFromAdmin(m *tgbotapi.Message) {
	uid := m.From.ID

	if !b.sessions.IsRecording(uid) {
		// Forwarding a burst of files without /begin would otherwise produce one
		// identical reply per file.
		if b.sessions.PromptOnce(uid, 15*time.Second) {
			b.reply(m, "ℹ️ Start a bundle first with `/begin`, then send your files\\.")
		}
		return
	}

	fileName, fileType, placeholder := extractFileInfo(m)
	if placeholder {
		// Give generated names a unique index so photo albums and sticker
		// dumps do not sort into ten identical "photo.jpg" lines.
		fileName = indexFileName(fileName, b.sessions.Count(uid)+1)
	}

	msg := BundleMessage{
		ChatID:    m.Chat.ID,
		MessageID: m.MessageID,
		FileName:  fileName,
		FileType:  fileType,
	}

	chatID := m.Chat.ID

	// Append and (re)start the 1-second debounce window. No per-file reply is
	// sent here. Instead, once a full second passes with no new file arriving,
	// onFlush fires once with the complete sorted list — giving the admin a
	// single, clean summary instead of N noisy "Added …" messages.
	b.sessions.AppendAndDebounce(uid, msg, time.Second, func(sessionID int64, sorted []BundleMessage) {
		b.sendSortedList(uid, chatID, sessionID, sorted)
	})
}

// sendSortedList sends the admin the queued files in sorted order, split across
// as many messages as needed (Telegram caps a message at 4096 characters), with
// the Done/Cancel buttons on the final one. Called by the debounce callback
// after the 1-second quiet window.
func (b *Bot) sendSortedList(adminID, chatID, sessionID int64, msgs []BundleMessage) {
	// Leave room for the header and footer under the 4096-character limit.
	const maxChunk = 3500

	lines := make([]string, len(msgs))
	for i, m := range msgs {
		lines[i] = fmt.Sprintf("%d\\. `%s`\n", i+1, escMD(truncate(m.FileName, 50)))
	}
	chunks := packLines(lines, maxChunk)

	for i, chunk := range chunks {
		last := i == len(chunks)-1

		var sb strings.Builder
		if i == 0 {
			sb.WriteString(fmt.Sprintf(
				"\U0001f4e6 *%d file%s queued \u2014 sorted order:*\n\n",
				len(msgs), pluralS(len(msgs)),
			))
		} else {
			sb.WriteString(fmt.Sprintf("_continued \\(%d/%d\\)_\n", i+1, len(chunks)))
		}
		sb.WriteString(chunk)
		if last {
			sb.WriteString("\n_Send more files, or tap ✅ Done to save\\._")
		}

		out := tgbotapi.NewMessage(chatID, sb.String())
		out.ParseMode = tgbotapi.ModeMarkdownV2
		if last {
			out.ReplyMarkup = BuildSummaryKeyboard(sessionID)
		}

		var sent tgbotapi.Message
		err := b.apiDo("send summary", func() error {
			var e error
			sent, e = b.api.Send(out)
			return e
		})
		if err != nil {
			log.Printf("sendSortedList error: %v", err)
			continue
		}
		if last {
			b.sessions.AddSummary(adminID, chatID, sent.MessageID)
		}
	}
}

// ── /send <code> ──────────────────────────────────────────────────────────────

func (b *Bot) cmdSend(m *tgbotapi.Message) {
	code := normalizeCode(m.CommandArguments())
	if code == "" {
		b.reply(m, "Usage: `/send <code>`")
		return
	}
	if !validCode(code) {
		b.reply(m, fmt.Sprintf(
			"❌ `%s` is not a valid code — codes are %d letters/digits\\.",
			escMD(truncate(code, 20)), codeLength,
		))
		return
	}

	// Admins test a lot; everyone else is limited so a leaked code cannot make
	// the bot re-upload files in a loop.
	if !b.cfg.IsAdmin(m.From.ID) {
		if ok, wait := b.retrievals.allow(m.From.ID); !ok {
			b.reply(m, fmt.Sprintf("⏳ Too many requests — try again in %s\\.", humanWait(wait)))
			return
		}
	}

	msgs, err := b.db.GetBundle(code)
	if err != nil {
		log.Printf("GetBundle error: %v", err)
		b.reply(m, "⚠️ Internal error\\. Please try again\\.")
		return
	}
	if msgs == nil {
		b.reply(m, fmt.Sprintf("❌ Code `%s` not found\\.", escMD(code)))
		return
	}

	progressID := b.startProgress(m.Chat.ID, len(msgs))

	delivered, failed := 0, 0
	var firstErr error
	lastEdit := time.Now()

	for i, msg := range msgs {
		cp := tgbotapi.NewCopyMessage(m.Chat.ID, msg.ChatID, msg.MessageID)
		err := b.apiDo(fmt.Sprintf("copy %s/%d", code, msg.MessageID), func() error {
			_, e := b.api.CopyMessage(cp)
			return e
		})
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			log.Printf("CopyMessage error for %s msg %d: %v", code, msg.MessageID, err)
		} else {
			delivered++
		}

		// Keep the progress line moving on long bundles, but never flood.
		if progressID != 0 && i+1 < len(msgs) && (i+1)%5 == 0 && time.Since(lastEdit) >= 2*time.Second {
			b.updateProgress(m.Chat.ID, progressID, fmt.Sprintf("⏳ Sending *%d/%d*…", i+1, len(msgs)))
			lastEdit = time.Now()
		}
	}

	if err := b.db.TouchBundle(code); err != nil {
		log.Printf("TouchBundle error for %s: %v", code, err)
	}
	b.finishProgress(m.Chat.ID, progressID, delivered, failed, firstErr)
}

// startProgress posts a "sending" line and returns its message id (0 on failure).
func (b *Bot) startProgress(chatID int64, total int) int {
	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("⏳ Sending *%d* file%s…", total, pluralS(total)))
	msg.ParseMode = tgbotapi.ModeMarkdownV2

	var sent tgbotapi.Message
	if err := b.apiDo("send progress", func() error {
		var e error
		sent, e = b.api.Send(msg)
		return e
	}); err != nil {
		log.Printf("send progress error: %v", err)
		return 0
	}
	return sent.MessageID
}

func (b *Bot) updateProgress(chatID int64, messageID int, text string) {
	edit := tgbotapi.NewEditMessageText(chatID, messageID, text)
	edit.ParseMode = tgbotapi.ModeMarkdownV2
	if _, err := b.api.Request(edit); err != nil {
		log.Printf("edit progress error: %v", err)
	}
}

// finishProgress replaces the "sending" line with the outcome, naming the real
// reason for failures instead of blaming a deleted source message every time.
func (b *Bot) finishProgress(chatID int64, messageID, delivered, failed int, firstErr error) {
	var text string
	switch {
	case failed == 0:
		text = fmt.Sprintf("✅ Sent *%d* file%s\\.", delivered, pluralS(delivered))
	case delivered == 0:
		text = fmt.Sprintf(
			"⚠️ Could not deliver any of the *%d* files — %s",
			failed, deliveryFailureNote(firstErr),
		)
	default:
		text = fmt.Sprintf(
			"⚠️ Sent *%d* of *%d* files\\.\n_%d could not be delivered — %s_",
			delivered, delivered+failed, failed, deliveryFailureNote(firstErr),
		)
	}

	if messageID != 0 {
		b.updateProgress(chatID, messageID, text)
		return
	}
	b.sendText(chatID, text, nil)
}

// ── /listfiles ────────────────────────────────────────────────────────────────

func (b *Bot) cmdListFiles(m *tgbotapi.Message, page int) {
	total, err := b.db.CountBundles()
	if err != nil {
		b.reply(m, "⚠️ DB error\\.")
		return
	}
	if total == 0 {
		b.reply(m, "📂 No bundles stored yet\\.")
		return
	}

	pageSize := b.cfg.PageSize
	totalPages := (total + pageSize - 1) / pageSize
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}

	bundles, err := b.db.PageBundles(page*pageSize, pageSize)
	if err != nil {
		b.reply(m, "⚠️ DB error\\.")
		return
	}

	b.sendText(
		m.Chat.ID,
		ListMessageText(total, page, pageSize),
		BuildListKeyboard(bundles, page, totalPages),
	)
}

// ── /delete <code> [code …] ───────────────────────────────────────────────────

func (b *Bot) cmdDelete(m *tgbotapi.Message) {
	args := strings.Fields(m.CommandArguments())
	if len(args) == 0 {
		b.reply(m, "Usage: `/delete <code> [code …]`")
		return
	}

	codes := make([]string, 0, len(args))
	seen := make(map[string]bool, len(args))
	for _, arg := range args {
		code := normalizeCode(arg)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		b.reply(m, "Usage: `/delete <code> [code …]`")
		return
	}

	deleted, err := b.db.DeleteBundles(codes)
	if err != nil {
		log.Printf("DeleteBundles error: %v", err)
		b.reply(m, "⚠️ DB error during deletion\\.")
		return
	}

	notFound := int64(len(codes)) - deleted
	text := fmt.Sprintf("🗑 Deleted *%d* bundle%s\\.", deleted, pluralS(int(deleted)))
	if notFound > 0 {
		text += fmt.Sprintf("\n_%d code%s not found\\._", notFound, pluralS(int(notFound)))
	}
	b.reply(m, text)
}

// ── /stats ────────────────────────────────────────────────────────────────────

func (b *Bot) cmdStats(m *tgbotapi.Message) {
	total, err := b.db.CountBundles()
	if err != nil {
		b.reply(m, "⚠️ DB error\\.")
		return
	}

	var newest, oldest *Bundle
	if total > 0 {
		if bundles, err := b.db.PageBundles(0, 1); err == nil && len(bundles) > 0 {
			newest = bundles[0]
		}
		if bundles, err := b.db.PageBundles(total-1, 1); err == nil && len(bundles) > 0 {
			oldest = bundles[0]
		}
	}

	text := StatsText(total, newest, oldest)
	if b.cfg.TTLDays > 0 {
		text += fmt.Sprintf("\n_Bundles expire %d day%s after creation\\._", b.cfg.TTLDays, pluralS(b.cfg.TTLDays))
	}
	b.reply(m, text)
}

// ── Callback handler ──────────────────────────────────────────────────────────

func (b *Bot) handleCallback(cq *tgbotapi.CallbackQuery) {
	data := cq.Data

	// A callback query must be answered exactly once; answering twice makes
	// Telegram reject the second answer. Paths that need a popup alert answer
	// themselves and set answered, everything else falls through to the
	// silent acknowledgement below.
	answered := false
	defer func() {
		if !answered {
			b.api.Request(tgbotapi.NewCallback(cq.ID, ""))
		}
	}()

	if !b.cfg.IsAdmin(cq.From.ID) {
		answered = true
		b.api.Request(tgbotapi.NewCallbackWithAlert(cq.ID, "⛔ Admins only"))
		return
	}

	switch {
	case data == "noop":
		return

	case data == "close":
		if cq.Message != nil {
			b.api.Request(tgbotapi.NewDeleteMessage(cq.Message.Chat.ID, cq.Message.MessageID))
		}

	case strings.HasPrefix(data, cbDonePrefix):
		answered = b.handleDoneCallback(cq, data)

	case strings.HasPrefix(data, cbCancelPrefix):
		answered = b.handleCancelCallback(cq, data)

	case strings.HasPrefix(data, "page:"):
		if cq.Message != nil {
			b.refreshListMessage(cq.Message, parseTrailingInt(data, "page:"))
		}

	case strings.HasPrefix(data, "view:"):
		page, code, ok := parsePageCode(data, "view:")
		if ok && cq.Message != nil {
			b.showBundleView(cq.Message, page, code)
		}

	case strings.HasPrefix(data, "del:"):
		page, code, ok := parsePageCode(data, "del:")
		if ok && cq.Message != nil {
			b.confirmDeleteOne(cq.Message, page, code)
		}

	case strings.HasPrefix(data, "delok:"):
		page, code, ok := parsePageCode(data, "delok:")
		if ok && cq.Message != nil {
			b.deleteOne(cq.Message, page, code)
		}

	case strings.HasPrefix(data, "delpageok:"):
		if cq.Message != nil {
			b.deletePage(cq.Message, parseTrailingInt(data, "delpageok:"))
		}

	case strings.HasPrefix(data, "delpage:"):
		if cq.Message != nil {
			page := parseTrailingInt(data, "delpage:")
			b.editTextAndKeyboard(
				cq.Message,
				fmt.Sprintf("❓ Delete *all bundles on page %d*?", page+1),
				BuildConfirmDeletePage(page),
			)
		}

	case data == "delall":
		if cq.Message != nil {
			total, _ := b.db.CountBundles()
			b.editTextAndKeyboard(
				cq.Message,
				fmt.Sprintf("❓ Delete *all %d bundles*? This cannot be undone\\.", total),
				BuildConfirmDeleteAll(),
			)
		}

	case data == "delallok":
		if cq.Message != nil {
			b.deleteAll(cq.Message)
		}
	}
}

// staleButtonAlert reports why a session-bound button is no longer valid, or ""
// when it matches the current session.
func (b *Bot) staleButtonAlert(cq *tgbotapi.CallbackQuery, data, prefix string) string {
	btnSession := int64(parseTrailingInt(data, prefix))
	current := b.sessions.SessionID(cq.From.ID)

	switch {
	case current == 0:
		return "No active bundle — send /begin, then your files."
	case btnSession != current:
		return "That button belongs to an earlier bundle — use /done or the newest summary."
	}
	return ""
}

// handleDoneCallback saves the bundle on behalf of the ✅ Done button. It
// returns true when it answered the callback query itself.
func (b *Bot) handleDoneCallback(cq *tgbotapi.CallbackQuery, data string) bool {
	if cq.Message == nil {
		return false
	}
	if msg := b.staleButtonAlert(cq, data, cbDonePrefix); msg != "" {
		b.api.Request(tgbotapi.NewCallbackWithAlert(cq.ID, msg))
		b.clearKeyboard(cq.Message)
		return true
	}

	text, code, _ := b.finalizeBundle(cq.From.ID)
	if code != "" {
		b.sendText(cq.Message.Chat.ID, text, buildCopyCodeKeyboard(code))
		return false
	}
	b.sendText(cq.Message.Chat.ID, text, nil)
	return false
}

// handleCancelCallback discards the bundle on behalf of the 🗑 Cancel button.
func (b *Bot) handleCancelCallback(cq *tgbotapi.CallbackQuery, data string) bool {
	if cq.Message == nil {
		return false
	}
	if msg := b.staleButtonAlert(cq, data, cbCancelPrefix); msg != "" {
		b.api.Request(tgbotapi.NewCallbackWithAlert(cq.ID, msg))
		b.clearKeyboard(cq.Message)
		return true
	}

	refs := b.sessions.Summaries(cq.From.ID)
	if !b.sessions.Cancel(cq.From.ID) {
		b.sendText(cq.Message.Chat.ID, "No active bundle to cancel\\.", nil)
		return false
	}
	b.clearSummaryKeyboardsExcept(refs, cq.Message.Chat.ID, cq.Message.MessageID)
	b.clearKeyboard(cq.Message)
	b.sendText(cq.Message.Chat.ID, "🗑 Bundle discarded\\.", nil)
	return false
}

func (b *Bot) showBundleView(m *tgbotapi.Message, page int, code string) {
	bun, err := b.db.GetBundleMeta(code)
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}
	if bun == nil {
		b.editText(m, "❌ Bundle not found — it may already be deleted\\.")
		return
	}

	msgs, err := b.db.GetBundle(code)
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}

	b.editTextAndKeyboard(m, BundleViewText(bun, msgs), BuildBundleViewKeyboard(page, code))
}

func (b *Bot) confirmDeleteOne(m *tgbotapi.Message, page int, code string) {
	msgs, err := b.db.GetBundle(code)
	if err != nil || len(msgs) == 0 {
		b.editText(m, "❌ Bundle not found — it may already be deleted\\.")
		return
	}

	text := fmt.Sprintf(
		"❓ Delete bundle `%s`?\n_%d file%s will be removed\\._",
		escMD(code), len(msgs), pluralS(len(msgs)),
	)
	b.editTextAndKeyboard(m, text, BuildConfirmDeleteOne(page, code))
}

func (b *Bot) deleteOne(m *tgbotapi.Message, page int, code string) {
	deleted, err := b.db.DeleteBundle(code)
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}
	if !deleted {
		b.editText(m, fmt.Sprintf("⚠️ Code `%s` was already gone\\.", escMD(code)))
		return
	}
	b.refreshListMessage(m, page)
}

func (b *Bot) deletePage(m *tgbotapi.Message, page int) {
	if page < 0 {
		page = 0
	}
	codes, err := b.db.CodesOnPage(page*b.cfg.PageSize, b.cfg.PageSize)
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}
	if _, err := b.db.DeleteBundles(codes); err != nil {
		b.editText(m, "⚠️ DB error during deletion\\.")
		return
	}
	b.refreshListMessage(m, page)
}

func (b *Bot) deleteAll(m *tgbotapi.Message) {
	deleted, err := b.db.DeleteAllBundles()
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}
	b.editText(m, fmt.Sprintf("💣 Deleted all *%d* bundle%s\\.", deleted, pluralS(int(deleted))))
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func (b *Bot) requireAdmin(m *tgbotapi.Message) bool {
	if m.From != nil && b.cfg.IsAdmin(m.From.ID) {
		return true
	}
	b.reply(m, "⛔ This command is for admins only\\.")
	return false
}

func (b *Bot) reply(m *tgbotapi.Message, text string) {
	b.sendText(m.Chat.ID, text, nil)
}

func (b *Bot) replyWithKeyboard(m *tgbotapi.Message, text string, kb tgbotapi.InlineKeyboardMarkup) int {
	return b.sendText(m.Chat.ID, text, kb)
}

// sendText sends a MarkdownV2 message, retrying transient API failures, and
// returns the new message id (0 when the send failed). The markup is an
// interface so both standard inline keyboards and the copy_text keyboard can be
// attached.
func (b *Bot) sendText(chatID int64, text string, markup interface{}) int {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = tgbotapi.ModeMarkdownV2
	if markup != nil {
		msg.ReplyMarkup = markup
	}

	var sent tgbotapi.Message
	if err := b.apiDo("sendMessage", func() error {
		var e error
		sent, e = b.api.Send(msg)
		return e
	}); err != nil {
		log.Printf("send error: %v", err)
		return 0
	}
	return sent.MessageID
}

// editText rewrites a message and removes its inline keyboard. Editing only the
// text would leave the old buttons alive, which is how "No bundles stored yet"
// ended up sitting under a live "Delete ALL" button.
func (b *Bot) editText(m *tgbotapi.Message, text string) {
	edit := tgbotapi.NewEditMessageTextAndMarkup(
		m.Chat.ID, m.MessageID, text, tgbotapi.NewInlineKeyboardMarkup(),
	)
	edit.ParseMode = tgbotapi.ModeMarkdownV2
	if _, err := b.api.Request(edit); err != nil {
		log.Printf("edit text error: %v", err)
	}
}

func (b *Bot) editTextAndKeyboard(m *tgbotapi.Message, text string, kb tgbotapi.InlineKeyboardMarkup) {
	edit := tgbotapi.NewEditMessageTextAndMarkup(m.Chat.ID, m.MessageID, text, kb)
	edit.ParseMode = tgbotapi.ModeMarkdownV2
	if _, err := b.api.Request(edit); err != nil {
		log.Printf("edit text/keyboard error: %v", err)
	}
}

func (b *Bot) refreshListMessage(m *tgbotapi.Message, page int) {
	total, err := b.db.CountBundles()
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}
	if total == 0 {
		b.editText(m, "📂 No bundles stored yet\\.")
		return
	}

	pageSize := b.cfg.PageSize
	totalPages := (total + pageSize - 1) / pageSize
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}

	bundles, err := b.db.PageBundles(page*pageSize, pageSize)
	if err != nil {
		b.editText(m, "⚠️ DB error\\.")
		return
	}

	b.editTextAndKeyboard(m, ListMessageText(total, page, pageSize), BuildListKeyboard(bundles, page, totalPages))
}

// clearKeyboard removes the inline keyboard from a message.
func (b *Bot) clearKeyboard(m *tgbotapi.Message) {
	if m == nil {
		return
	}
	b.clearKeyboardAt(m.Chat.ID, m.MessageID)
}

func (b *Bot) clearKeyboardAt(chatID int64, messageID int) {
	empty := tgbotapi.NewInlineKeyboardMarkup()
	if _, err := b.api.Request(tgbotapi.NewEditMessageReplyMarkup(chatID, messageID, empty)); err != nil {
		log.Printf("clear keyboard %d/%d: %v", chatID, messageID, err)
	}
}

// clearSummaryKeyboards strips Done/Cancel from every summary of the bundle that
// is being finished, so no stale button remains tappable.
func (b *Bot) clearSummaryKeyboards(refs []summaryRef) {
	for _, ref := range refs {
		b.clearKeyboardAt(ref.ChatID, ref.MessageID)
	}
}

// clearSummaryKeyboardsExcept skips the message the admin just tapped, which the
// caller clears separately.
func (b *Bot) clearSummaryKeyboardsExcept(refs []summaryRef, chatID int64, messageID int) {
	for _, ref := range refs {
		if ref.ChatID == chatID && ref.MessageID == messageID {
			continue
		}
		b.clearKeyboardAt(ref.ChatID, ref.MessageID)
	}
}

// ── File-detection helpers ────────────────────────────────────────────────────

func hasFile(m *tgbotapi.Message) bool {
	return m.Document != nil || m.Photo != nil || m.Video != nil ||
		m.Audio != nil || m.Voice != nil || m.VideoNote != nil ||
		m.Animation != nil || m.Sticker != nil
}

// extractFileInfo returns the display name, the type and whether the name is a
// generated placeholder (photos, stickers and friends carry no file name).
func extractFileInfo(m *tgbotapi.Message) (fileName, fileType string, placeholder bool) {
	switch {
	case m.Document != nil:
		if m.Document.FileName == "" {
			return "document", "document", true
		}
		return m.Document.FileName, "document", false
	case m.Photo != nil:
		return "photo.jpg", "photo", true
	case m.Video != nil:
		if m.Video.FileName == "" {
			return "video.mp4", "video", true
		}
		return m.Video.FileName, "video", false
	case m.Audio != nil:
		if m.Audio.FileName == "" {
			return "audio", "audio", true
		}
		return m.Audio.FileName, "audio", false
	case m.Voice != nil:
		return "voice.ogg", "voice", true
	case m.VideoNote != nil:
		return "video_note.mp4", "video_note", true
	case m.Animation != nil:
		if m.Animation.FileName == "" {
			return "animation.gif", "animation", true
		}
		return m.Animation.FileName, "animation", false
	case m.Sticker != nil:
		return "sticker", "sticker", true
	}
	return "file", "unknown", true
}

// indexFileName turns a placeholder name into a unique one: "photo.jpg" with
// index 3 becomes "photo_3.jpg".
func indexFileName(name string, index int) string {
	if dot := strings.LastIndex(name, "."); dot > 0 {
		return fmt.Sprintf("%s_%d%s", name[:dot], index, name[dot:])
	}
	return fmt.Sprintf("%s_%d", name, index)
}

// ── Code helpers ──────────────────────────────────────────────────────────────

// normalizeCode accepts what users actually paste: the bare code, "@code",
// "/send code", or a t.me deep link. Codes are stored lowercase.
func normalizeCode(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "start="); i >= 0 {
		s = s[i+len("start="):]
		if j := strings.IndexAny(s, "&#? "); j >= 0 {
			s = s[:j]
		}
	}
	if i := strings.LastIndexAny(s, "/ "); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimPrefix(s, "@")
	return strings.ToLower(strings.TrimSpace(s))
}

// validCode reports whether s has the shape of a bundle code.
func validCode(s string) bool {
	if len(s) != codeLength {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// ── Callback-data helpers ─────────────────────────────────────────────────────

// parsePageCode splits "<prefix><page>:<code>" callback data.
func parsePageCode(data, prefix string) (page int, code string, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(data, prefix), ":", 2)
	if len(parts) != 2 {
		return 0, "", false
	}
	n, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, "", false
	}
	return n, parts[1], true
}

func parseTrailingInt(s, prefix string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(s, prefix))
	return n
}
