# Telegram Forwarder Bot

> [!IMPORTANT]
> ## ⚠️ AI-Generated Project
> **This entire project — every line of code, every config file, and this README — was written by [Claude](https://claude.ai) (Anthropic). It was not written by a human developer.**
>
> No code was manually authored. The bot was built iteratively through a conversation with Claude, including debugging, fixing driver compatibility issues, resolving SQLite concurrency bugs, schema refactors, and UI tweaks — all AI-generated.
>
> Use in production at your own discretion.

---

A Telegram bot that lets admins store bundles of files behind anonymous 9-character codes.
Users retrieve files with `/send <code>` — they never see who uploaded the files or from which chat.

---

## Features

| Feature | Detail |
|---|---|
| **Bundle support** | One code can deliver multiple files, sent to the user in order |
| **Automatic sorting** | Files in a bundle are always sorted in natural alphanumeric order at save time — `S01E02` before `S01E10`, regardless of the order Telegram forwarded them |
| **Debounced bulk feedback** | When forwarding many files at once, the bot waits 1 second after the last file arrives before sending a single sorted summary — no per-file message spam |
| **One-tap save** | That summary carries a **✅ Done** button (and a 🗑 Cancel), so finishing a bundle no longer requires typing `/done` |
| **Bundle inspector** | `/listfiles` → tap a bundle to see its stored file names, creation date and last-used date before deleting it |
| **Reliable long bundles** | Summaries longer than Telegram's 4096-character limit are split across messages; the Done button always ends up on the last one |
| **Retry on rate limits** | Telegram `429`/`5xx` responses are retried with the server's `retry_after`; `/send` reports the real reason a file failed, once per batch |
| **Anonymous delivery** | Uses `CopyMessage` (not `ForwardMessage`), so no source chat or uploader is ever revealed |
| **Random codes** | Cryptographically random 9-char alphanumeric (`a–z`, `0–9`) via `crypto/rand`, collision-checked |
| **Supported file types** | Documents, photos, videos, audio, voice notes, video notes, animations, stickers |
| **Paginated admin list** | `/listfiles` with inline keyboard — handles hundreds of bundles cleanly |
| **Bulk delete** | Delete by code(s), delete whole page, or wipe everything — all with confirm prompts |
| **Concurrent-safe writes** | `sync.Mutex` on all DB writes; updates are serialised per chat so `/done` can never overtake a forwarded file |
| **Pure-Go SQLite** | `modernc.org/sqlite` in WAL mode with foreign keys on — no CGO, no gcc, works on Windows out of the box |
| **Deep links** | Every bundle gets a `t.me/yourbot?start=<code>` link for easy sharing |
| **Optional retention** | `BUNDLE_TTL_DAYS` expires old bundles automatically; bundles also track when they were last retrieved |
| **Abuse protection** | Non-admin retrievals are rate limited, so a leaked code cannot be farmed in a loop |
| **Tested** | Unit tests for sorting, sessions, callbacks, the database layer and the update dispatcher; CI runs `gofmt`, `vet`, `build` and `go test -race` |
| **Docker ready** | Single binary, minimal Alpine image, `compose.yaml` included, runs unprivileged |

---

## Quick Start

### Prerequisites

- Go 1.25+
- A bot token from [@BotFather](https://t.me/BotFather)
- Your Telegram user ID — get it from [@userinfobot](https://t.me/userinfobot)

### 1. Clone & configure

```bash
git clone https://github.com/driftywinds/tg-forwarder
cd tg-forwarder
copy .env.example .env
# Edit .env — fill in BOT_TOKEN and ADMIN_IDS
```

### 2. Run

```bash
go mod tidy
go run .
```

### 3. Build a binary

```bash
go build -o tg-forwarder.exe .
```

---

## Configuration

All config is via `.env` file (or plain environment variables):

| Variable | Required | Default | Description |
|---|---|---|---|
| `BOT_TOKEN` | ✅ | — | Token from @BotFather |
| `ADMIN_IDS` | ✅ | — | Comma-separated Telegram user IDs |
| `DB_PATH` | ❌ | `filestore.db` | Path to SQLite database file |
| `PAGE_SIZE` | ❌ | `8` | Bundles shown per page in `/listfiles` |
| `BUNDLE_TTL_DAYS` | ❌ | `0` (never) | Delete bundles this many days after creation. Swept at startup and every 12 hours |
| `PROXY_URL` | ❌ | — | SOCKS5 proxy for the Telegram API (see `.env.example`) |

---

## Commands

### User commands
| Command | Description |
|---|---|
| `/send <code>` | Retrieve all files in a bundle by its 9-char code |
| `/help` | Show help |

### Admin commands
| Command | Description |
|---|---|
| `/begin` | Start a new bundle recording session |
| `/done` | End the session, save the bundle, receive the code (or tap the **✅ Done** button on the summary) |
| `/cancel` | Discard the current bundle without saving |
| `/listfiles` | Browse, inspect and delete stored bundles with inline pagination |
| `/delete code1 [code2 …]` | Delete one or more bundles by code |
| `/stats` | Show total count, newest/oldest bundle |
| `/help` | Show admin help |

---

## Admin workflow

Creating a bundle is a three-step process:

```
/begin
```
The bot confirms the session is open and offers **✅ Done** / **🗑 Cancel** buttons, so you rarely need to type a command. Now send as many files as you want — one at a time or in bulk.

The bot stays silent while files are arriving and sends **one consolidated message** about a second after the last file lands, showing the full sorted list. A single file gets the same treatment, just with one line:

```
📦 20 files queued — sorted order:

1. `Heated_Rivalry_S01E01_Rookies_1080p...`
2. `Heated_Rivalry_S01E02_Olympians_108...`
3. `Heated_Rivalry_S01E03_1080p_AMZN_WE...`
...
20. `Heated_Rivalry_S01E20_...`

Send more files, or tap ✅ Done to save.
[ ✅ Done — save bundle ]  [ 🗑 Cancel ]
```
Files are sorted using natural alphanumeric order — dot, dash and underscore separators are treated as equivalent, and numeric segments are compared as integers so `S01E09` always sorts before `S01E10`. Bundles bigger than ~60 files are split across a few messages; the buttons always land on the last one.

When all files are sent, tap **✅ Done** — or, if you prefer typing:
```
/done
```
Both do the same thing. The button is stripped from the summary once used. A leftover button from a finished or earlier bundle is safe to tap: it just shows a hint and is removed, and it can never save the bundle you are building now (every button is bound to the bundle it was sent for). If the database write fails, the queued files are put back and the reply tells you to tap Done again — nothing is lost.
The bot saves the bundle and replies with the code, a **📋 Copy code** button and a ready-to-share deep link:
```
✅ Bundle saved!

Code: abcd56789
Files: 10

Share this code or link:
/send abcd56789
🔗 https://t.me/yourbotname?start=abcd56789
```

To discard a bundle mid-session without saving, tap **🗑 Cancel** or send:
```
/cancel
```

> Sending a file to the bot **outside** of a `/begin` session will not create a code — the bot will prompt you to use `/begin` first (once per burst, not once per file).

---

## Deep links

Every bundle gets a shareable Telegram deep link:

```
https://t.me/yourbotname?start=<code>
```

When a user clicks the link, Telegram opens the bot and automatically sends `/start <code>`, which delivers all files in the bundle. If the user has never opened the bot before, Telegram shows a **Start** button they must tap first — this is a Telegram platform restriction and cannot be bypassed.

`/send` also accepts what people actually paste: the bare code, `@code`, `/send code`, or a whole `t.me/...?start=code` link — and it is case-insensitive.

Retrieval sends a single progress line ("⏳ Sending 24 files…") that is edited in place as the files go out, and finishes with either "✅ Sent 24 files" or a warning naming the real reason for any failures (source message gone, Telegram rate limit, server error). Non-admin users are limited to 8 retrievals per 10 minutes.

---

## Admin UI — `/listfiles`

```
📂 Bundle Store — 10 bundles
Page 1 of 2 · showing 1–8 · tap a row for details

📦  z449nia67  ·  10 files  ·  03 Mar 26
📦  r6ldh81sf  ·  4 files   ·  03 Mar 26
📦  pf9vmysdi  ·  1 file    ·  03 Mar 26
...

[ 1 / 2 ]  [ Next ▶ ]
[ 🗑 Delete This Page ]  [ 💣 Delete ALL ]  [ ✖ Close ]
```

Tapping a bundle row opens a detail view with its stored file names, creation date and last-used date:

```
📦 `z449nia67`
*10* files
_Created 03 Mar 2026, 14:22 UTC_
_Last used 04 Mar 2026, 09:10 UTC_

1. 📄 `Heated_Rivalry_S01E01_Rookies_1080p.mkv`
2. 📄 `Heated_Rivalry_S01E02_Olympians_1080p.mkv`
...
[ 🗑 Delete bundle ]  [ ◀ Back ]
```

Deleting asks for confirmation, and every ❌ Cancel / ◀ Back returns you to the page you came from (page position is carried in the buttons). Bulk actions also require a confirmation tap.

---

## Docker

```bash
docker compose up -d
```

The `compose.yaml` builds the image locally (`build: .`) and reads your `.env` file. `./data/` on the host holds the database so it survives container rebuilds:

```
./data/filestore.db   ← persisted on the host
```

The container runs as an unprivileged user (UID 1000). When using the bind mount, the host directory must be writable by that user:

```bash
mkdir -p data && sudo chown -R 1000:1000 data
```

Or switch `compose.yaml` to a named volume and let Docker manage ownership.

---

## Database schema

Two tables, with cascade deletes so removing a bundle cleans up all its messages automatically:

```sql
bundles (code, created_at, last_accessed_at)
bundle_messages (id, code → bundles, chat_id, message_id, file_name, file_type, position)
```

The database opens in WAL mode with `foreign_keys` on and a 5-second busy timeout. Older databases are migrated in place (the `last_accessed_at` column is added automatically).

---

## Testing

```bash
go test ./...          # unit tests
go test -race ./...    # with the race detector (needs cgo)
```

CI (`.github/workflows/ci.yml`) runs `gofmt`, `go vet`, `go build` and `go test -race` on every push and pull request.

---

## Code format

- Length: **9 characters**
- Charset: `a–z` + `0–9` (36 characters)
- Generated with `crypto/rand` — not sequential, not predictable
- Collision space: 36⁹ ≈ 101 billion possible codes
- Each new code is checked against the DB before use

---

## Project structure

```
tg-forwarder/
├── main.go        ← entry point, expiry sweep, update loop
├── config.go      ← env var loading & admin check
├── dispatch.go    ← per-chat serialised update queue + panic recovery
├── db.go          ← SQLite CRUD, schema/migrations, code generation, write mutex
├── session.go     ← in-memory recording session store (thread-safe)
├── handlers.go    ← all command & callback handlers
├── api.go         ← Telegram retry/backoff and error classification
├── limits.go      ← per-user retrieval rate limit
├── sort.go        ← natural alphanumeric sort for bundle filenames
├── keyboard.go    ← inline keyboard builders & text formatters
├── *_test.go      ← unit tests
├── .github/workflows/ci.yml
├── go.mod
├── compose.yml
├── Dockerfile
└── .env.example
```

---

## Known limitations

- `CopyMessage` references the original messages in the bot's chat: if you delete an uploaded message there, that file can no longer be delivered — the recipient is told which files failed and why (once per batch, not once per file)
- SQLite is single-writer; writes are serialised via mutex and WAL keeps reads non-blocking (fine for any realistic bot load)
- Recording sessions live in memory, so a bot restart discards an in-progress bundle — retry the forward after restarting
- Telegram caps button labels at ~64 characters; bundle rows show code, file count and date only
- The **📋 Copy code** button uses Bot API 7.11 `copy_text`, which `tgbotapi v5` does not model — it is sent as a small typed JSON struct instead