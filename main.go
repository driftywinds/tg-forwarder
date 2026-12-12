package main

import (
	"log"
	"net/http"
	"os"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/joho/godotenv"
)

func main() {
	// Load .env if present (ignored in production where env vars are set externally)
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		log.Printf("Warning: could not load .env file: %v", err)
	}

	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("Config error: %v", err)
	}

	db, err := openDB(cfg.DBPath)
	if err != nil {
		log.Fatalf("DB error: %v", err)
	}
	defer db.Close()
	log.Printf("Database opened: %s", cfg.DBPath)

	// Build the HTTP client (with or without proxy) before connecting to Telegram.
	// NewBotAPIWithClient calls getMe internally, so the proxy must be in place first.
	var httpClient *http.Client
	if cfg.ProxyURL != "" {
		pxyClient, pxyErr := newProxyHTTPClient(cfg.ProxyURL)
		if pxyErr != nil {
			log.Fatalf("Proxy error: %v", pxyErr)
		}
		httpClient = pxyClient
		log.Printf("Using SOCKS5 proxy: %s", proxyAddr(cfg.ProxyURL))
	} else {
		httpClient = &http.Client{}
		log.Printf("No proxy configured (set PROXY_URL to use one)")
	}

	api, err := tgbotapi.NewBotAPIWithClient(cfg.BotToken, tgbotapi.APIEndpoint, httpClient)
	if err != nil {
		log.Fatalf("Telegram API error: %v", err)
	}
	log.Printf("Logged in as @%s", api.Self.UserName)

	bot := NewBot(api, db, cfg)

	if cfg.TTLDays > 0 {
		go runExpirySweep(db, cfg.TTLDays)
	}

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := api.GetUpdatesChan(u)
	log.Printf("Listening for updates … (admins: %d configured)", len(cfg.AdminIDs))

	// Updates are serialised per chat: Telegram delivers them in order and the
	// bot depends on that order (a file forwarded just before /done must be
	// queued first). Other chats keep running in parallel.
	dispatcher := newChatDispatcher()
	for update := range updates {
		upd := update
		dispatcher.submit(chatKey(upd), func() { bot.HandleUpdate(upd) })
	}
}

// runExpirySweep deletes bundles older than ttlDays at startup and then twice a
// day, so dead codes do not accumulate forever.
func runExpirySweep(db *DB, ttlDays int) {
	sweep := func() {
		cutoff := time.Now().UTC().AddDate(0, 0, -ttlDays)
		n, err := db.DeleteExpired(cutoff)
		if err != nil {
			log.Printf("expiry sweep: %v", err)
			return
		}
		if n > 0 {
			log.Printf("expiry sweep: removed %d bundle(s) older than %d day(s)", n, ttlDays)
		}
	}

	sweep()
	ticker := time.NewTicker(12 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		sweep()
	}
}
