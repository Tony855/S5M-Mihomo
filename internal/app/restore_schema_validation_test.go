package app

import (
	"path/filepath"
	"testing"
)

func TestValidateBackupDatabaseRejectsRequiredViewInsteadOfTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "view.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	if err := store.CreateUser("admin", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("ALTER TABLE users RENAME TO users_data"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("CREATE VIEW users AS SELECT id, username, password_hash, role, enabled FROM users_data"); err != nil {
		t.Fatal(err)
	}

	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("backup with a view in place of the users table must be rejected")
	}
}

func TestValidateBackupDatabaseRejectsForeignKeyViolations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign-key.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	if err := store.CreateUser("admin", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("CREATE TABLE restore_parent (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("CREATE TABLE restore_child (parent_id INTEGER REFERENCES restore_parent(id))"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("INSERT INTO restore_child(parent_id) VALUES (404)"); err != nil {
		t.Fatal(err)
	}

	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("backup with a foreign key violation must be rejected")
	}
}


func TestValidateBackupDatabaseRejectsBackupWithoutEnabledAdmin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operator-only.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	if err := store.CreateUser("operator", "hash", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("backup without an enabled admin must be rejected")
	}
}

func TestValidateBackupDatabaseRejectsDisabledAdmin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disabled-admin.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	if err := store.CreateUser("admin", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("UPDATE users SET enabled = 0 WHERE username = 'admin'"); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err == nil {
		t.Fatal("backup without an enabled admin must be rejected")
	}
}
