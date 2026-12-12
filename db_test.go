package main

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func insertTestBundle(t *testing.T, db *DB, names ...string) string {
	t.Helper()
	msgs := make([]BundleMessage, len(names))
	for i, n := range names {
		msgs[i] = BundleMessage{ChatID: 1, MessageID: i + 1, FileName: n, FileType: "document"}
	}
	code, err := db.InsertBundle(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// TestPragmasAreApplied guards the DSN fix: modernc's driver ignores
// _journal_mode/_busy_timeout, so without the _pragma parameters the database
// silently ran without WAL and without foreign-key enforcement.
func TestPragmasAreApplied(t *testing.T) {
	db := openTestDB(t)

	var journalMode string
	if err := db.conn.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var fk int
	if err := db.conn.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Fatalf("foreign_keys = %d, want 1", fk)
	}

	var busy int
	if err := db.conn.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busy)
	}
}

func TestInsertAndGetBundle(t *testing.T) {
	db := openTestDB(t)
	code := insertTestBundle(t, db, "S01E03.mkv", "S01E01.mkv", "S01E02.mkv")

	if len(code) != codeLength {
		t.Fatalf("code length = %d, want %d", len(code), codeLength)
	}

	msgs, err := db.GetBundle(code)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("files = %d, want 3", len(msgs))
	}
	// Stored in insertion order; the caller sorts before inserting.
	if msgs[0].FileName != "S01E03.mkv" || msgs[0].Position != 0 {
		t.Fatalf("first message = %+v", msgs[0])
	}

	if missing, err := db.GetBundle("nosuchcode"); err != nil || missing != nil {
		t.Fatalf("missing bundle = (%v, %v), want (nil, nil)", missing, err)
	}
}

func TestDeleteBundleCascadesMessages(t *testing.T) {
	db := openTestDB(t)
	code := insertTestBundle(t, db, "a.mkv", "b.mkv")

	deleted, err := db.DeleteBundle(code)
	if err != nil || !deleted {
		t.Fatalf("DeleteBundle = (%v, %v)", deleted, err)
	}

	var orphans int
	if err := db.conn.QueryRow(
		"SELECT COUNT(*) FROM bundle_messages WHERE code = ?", code,
	).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("%d orphaned message rows left behind (cascade did not fire)", orphans)
	}
}

func TestDeleteAllCascadesMessages(t *testing.T) {
	db := openTestDB(t)
	insertTestBundle(t, db, "a.mkv")
	insertTestBundle(t, db, "b.mkv")

	if _, err := db.DeleteAllBundles(); err != nil {
		t.Fatal(err)
	}

	var orphans int
	if err := db.conn.QueryRow("SELECT COUNT(*) FROM bundle_messages").Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("%d orphaned message rows left behind", orphans)
	}
}

// TestPaginationIsStable covers the tie-break fix: bundles created in the same
// second must not shuffle between pages.
func TestPaginationIsStable(t *testing.T) {
	db := openTestDB(t)
	for i := 0; i < 5; i++ {
		insertTestBundle(t, db, "file.mkv")
	}

	all, err := db.PageBundles(0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 {
		t.Fatalf("bundles = %d, want 5", len(all))
	}

	for offset := 0; offset < 5; offset++ {
		page, err := db.PageBundles(offset, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 1 || page[0].Code != all[offset].Code {
			t.Fatalf("offset %d returned %v, want %q", offset, page, all[offset].Code)
		}
	}

	// The page contents must match what CodesOnPage would delete.
	codes, err := db.CodesOnPage(0, 5)
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if codes[i] != all[i].Code {
			t.Fatalf("CodesOnPage %v does not match the rendered page", codes)
		}
	}
}

func TestTouchBundleRecordsAccess(t *testing.T) {
	db := openTestDB(t)
	code := insertTestBundle(t, db, "a.mkv")

	meta, err := db.GetBundleMeta(code)
	if err != nil || meta == nil {
		t.Fatalf("GetBundleMeta = (%v, %v)", meta, err)
	}
	if meta.FileCount != 1 {
		t.Fatalf("file count = %d, want 1", meta.FileCount)
	}
	if !meta.LastAccessed.IsZero() {
		t.Fatal("a fresh bundle should not have a last-access time")
	}

	if err := db.TouchBundle(code); err != nil {
		t.Fatal(err)
	}
	meta, err = db.GetBundleMeta(code)
	if err != nil {
		t.Fatal(err)
	}
	if meta.LastAccessed.IsZero() {
		t.Fatal("last access was not recorded")
	}
}

func TestGetBundleMetaMissing(t *testing.T) {
	db := openTestDB(t)
	meta, err := db.GetBundleMeta("nosuchcode")
	if err != nil || meta != nil {
		t.Fatalf("GetBundleMeta = (%v, %v), want (nil, nil)", meta, err)
	}
}

func TestDeleteExpired(t *testing.T) {
	db := openTestDB(t)
	oldCode := insertTestBundle(t, db, "old.mkv")
	newCode := insertTestBundle(t, db, "new.mkv")

	// Backdate one bundle by a week.
	if _, err := db.conn.Exec(
		"UPDATE bundles SET created_at = ? WHERE code = ?",
		time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339), oldCode,
	); err != nil {
		t.Fatal(err)
	}

	n, err := db.DeleteExpired(time.Now().UTC().AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("deleted %d bundles, want 1", n)
	}

	if msgs, err := db.GetBundle(oldCode); err != nil || msgs != nil {
		t.Fatalf("expired bundle still present: (%v, %v)", msgs, err)
	}
	if msgs, err := db.GetBundle(newCode); err != nil || msgs == nil {
		t.Fatalf("fresh bundle was removed: (%v, %v)", msgs, err)
	}
}

// TestMigrateAddsLastAccessedColumn ensures an existing database upgrades in
// place instead of failing on the new column.
func TestMigrateAddsLastAccessedColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`
		CREATE TABLE bundles (
			code       TEXT PRIMARY KEY,
			created_at TEXT NOT NULL
		);
		CREATE TABLE bundle_messages (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			code       TEXT    NOT NULL REFERENCES bundles(code) ON DELETE CASCADE,
			chat_id    INTEGER NOT NULL,
			message_id INTEGER NOT NULL,
			file_name  TEXT    NOT NULL DEFAULT 'file',
			file_type  TEXT    NOT NULL DEFAULT 'document',
			position   INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO bundles (code, created_at) VALUES ('legacy123', '2026-01-01T00:00:00Z');
		INSERT INTO bundle_messages (code, chat_id, message_id, file_name, file_type, position)
			VALUES ('legacy123', 1, 2, 'old.mkv', 'document', 0);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := openDB(path)
	if err != nil {
		t.Fatalf("migrating a legacy database failed: %v", err)
	}
	defer db.Close()

	meta, err := db.GetBundleMeta("legacy123")
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil || meta.FileCount != 1 {
		t.Fatalf("legacy bundle not readable after migration: %+v", meta)
	}
	if err := db.TouchBundle("legacy123"); err != nil {
		t.Fatalf("new column not usable: %v", err)
	}
}
