package app

import (
	"path/filepath"
	"testing"
)

func TestRestoreDatabaseRollsBackPartialChangesOnStatementFailure(t *testing.T) {
	dir := t.TempDir()
	target, err := OpenStore(filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.db.Close()

	source, err := OpenStore(filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := target.CreateUser("preserved", "hash-before", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := source.CreateUser("incoming", "hash-after", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := source.db.Close(); err != nil {
		t.Fatal(err)
	}

	// Fail after restoreDatabase has deleted the target users, but before the
	// replacement row can be inserted. The enclosing transaction must restore
	// the original row rather than leaving the users table empty.
	_, err = target.db.Exec(`
		CREATE TRIGGER reject_restore_user
		BEFORE INSERT ON users
		WHEN NEW.username = 'incoming'
		BEGIN
			SELECT RAISE(ABORT, 'forced restore insert failure');
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	backupPath, err := restoreDatabase(target, filepath.Join(dir, "backups"), filepath.Join(dir, "source.db"))
	if err == nil {
		t.Fatal("expected restore statement failure")
	}
	if backupPath == "" {
		t.Fatal("restore failure did not return the pre-restore backup path")
	}
	if _, statErr := filepath.Abs(backupPath); statErr != nil {
		t.Fatalf("invalid pre-restore backup path: %v", statErr)
	}

	var username string
	if err := target.db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatalf("read target after failed restore: %v", err)
	}
	if username != "preserved" {
		t.Fatalf("target user after failed restore = %q, want preserved", username)
	}

	backup, err := OpenStore(backupPath)
	if err != nil {
		t.Fatalf("pre-restore backup cannot be opened: %v", err)
	}
	defer backup.db.Close()
	if err := backup.db.QueryRow("SELECT username FROM users").Scan(&username); err != nil {
		t.Fatalf("read pre-restore backup: %v", err)
	}
	if username != "preserved" {
		t.Fatalf("pre-restore backup user = %q, want preserved", username)
	}
}
