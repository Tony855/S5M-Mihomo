package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateBackupDatabaseRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(path, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("expected corrupt database to be rejected")
	}
}

func TestValidateBackupDatabaseRequiresAdminAndSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("expected database without administrator to be rejected")
	}
	if err := store.CreateUser("admin", "bcrypt-hash", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err != nil {
		t.Fatalf("valid backup rejected: %v", err)
	}
}

func TestRestoreDatabaseIsTransactionalAndCreatesPreRestoreBackup(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.db")
	sourcePath := filepath.Join(dir, "source.db")
	target, err := OpenStore(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer target.db.Close()
	source, err := OpenStore(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := target.CreateUser("before", "hash-before", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := source.CreateUser("after", "hash-after", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := source.db.Exec("INSERT INTO settings(key,value) VALUES('restore-test','restored')"); err != nil {
		t.Fatal(err)
	}
	if _, err := source.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if err := source.db.Close(); err != nil {
		t.Fatal(err)
	}

	backupPath, err := restoreDatabase(target, filepath.Join(dir, "backups"), sourcePath)
	if err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("pre-restore backup missing: %v", err)
	}
	var username string
	if err := target.db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatal(err)
	}
	if username != "after" {
		t.Fatalf("restored username = %q, want after", username)
	}
	var setting string
	if err := target.db.QueryRow("SELECT value FROM settings WHERE key='restore-test'").Scan(&setting); err != nil {
		t.Fatal(err)
	}
	if setting != "restored" {
		t.Fatalf("restored setting = %q, want restored", setting)
	}

	backup, err := OpenStore(backupPath)
	if err != nil {
		t.Fatalf("pre-restore backup cannot be opened: %v", err)
	}
	defer backup.db.Close()
	if err := backup.db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatal(err)
	}
	if username != "before" {
		t.Fatalf("pre-restore backup username = %q, want before", username)
	}
}

func TestRestoreDatabaseRejectsInvalidBackupWithoutChangingCurrentData(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.db")
	target, err := OpenStore(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer target.db.Close()
	if err := target.CreateUser("preserved", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(badPath, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreDatabase(target, filepath.Join(dir, "backups"), badPath); err == nil {
		t.Fatal("expected invalid backup to fail")
	}
	var username string
	if err := target.db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatal(err)
	}
	if username != "preserved" {
		t.Fatalf("current database changed after rejected restore: %q", username)
	}
}

func TestSQLiteSnapshotContainsCommittedWALData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.CreateUser("snapshot", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := createSQLiteSnapshot(store, filepath.Join(dir, "backups"), "test")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteFileURI(snapshot, true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var username string
	if err := db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatal(err)
	}
	if username != "snapshot" {
		t.Fatalf("snapshot username = %q, want snapshot", username)
	}
}

func TestMaxRestoreUploadIs128MiB(t *testing.T) {
	const want = 128 << 20
	if maxRestoreUpload != want {
		t.Fatalf("maxRestoreUpload = %d, want %d", maxRestoreUpload, want)
	}
}

func TestOpenStoreRestrictsDatabaseFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s5m.db")
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("database permissions = %04o, want 0600", got)
	}
}

func TestSQLiteSnapshotHasPrivateModeAndDurableDirectoryEntry(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	backupDir := filepath.Join(dir, "backups")
	snapshot, err := createSQLiteSnapshot(store, backupDir, "durability")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(snapshot)
	if err != nil {
		t.Fatalf("snapshot directory entry missing after successful return: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("snapshot mode = %04o, want 0600", got)
	}
	if got, err := filepath.Rel(backupDir, snapshot); err != nil || got == "." || strings.Contains(got, string(filepath.Separator)) {
		t.Fatalf("snapshot path %q is not a direct child of backup directory", snapshot)
	}
	if err := syncDirectory(backupDir); err != nil {
		t.Fatalf("backup directory cannot be synced: %v", err)
	}
}
