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

func TestValidateBackupDatabaseRejectsInvalidProxyRecords(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{name: "unsupported type", query: `UPDATE proxies SET type = 'hysteria2' WHERE name = 'node'`},
		{name: "invalid port", query: `UPDATE proxies SET port = 70000 WHERE name = 'node'`},
		{name: "invalid source CIDR", query: `UPDATE proxies SET source_cidr = '192.0.2.0/99' WHERE name = 'node'`},
		{name: "malformed extra JSON", query: `UPDATE proxies SET config_json = '{' WHERE name = 'node'`},
		{name: "non-object extra JSON", query: `UPDATE proxies SET config_json = '[]' WHERE name = 'node'`},
		{name: "invalid enabled flag", query: `UPDATE proxies SET enabled = 2 WHERE name = 'node'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-proxy.db")
			store, err := OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			if err := store.CreateUser("admin", "hash", "admin"); err != nil {
				t.Fatal(err)
			}
			proxy := &Proxy{Name: "node", Mode: "proxy", Type: "socks5", Server: "192.0.2.10", Port: 1080, SourceCIDR: "192.0.2.0/24", Extra: map[string]any{}, Enabled: true}
			if err := store.CreateProxy(proxy); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(tc.query); err != nil {
				t.Fatal(err)
			}
			if err := validateBackupDatabase(path); err == nil {
				t.Fatal("backup with invalid proxy data must be rejected")
			}
		})
	}
}

func TestValidateBackupDatabaseAcceptsValidProxyRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valid-proxy.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.CreateUser("admin", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	proxy := &Proxy{Name: "node", Mode: "proxy", Type: "socks5", Server: "192.0.2.10", Port: 1080, SourceCIDR: "192.0.2.0/24", Extra: map[string]any{"username": "alice"}, Enabled: true}
	if err := store.CreateProxy(proxy); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err != nil {
		t.Fatalf("valid backup proxy record rejected: %v", err)
	}
}

func TestValidateBackupDatabaseRejectsInvalidUserRecords(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{name: "blank username", query: `UPDATE users SET username = '   ' WHERE id = 1`},
		{name: "blank password hash", query: `UPDATE users SET password_hash = '' WHERE id = 1`},
		{name: "blank role", query: `UPDATE users SET role = ' ' WHERE id = 1`},
		{name: "invalid enabled flag", query: `UPDATE users SET enabled = 2 WHERE id = 1`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-user.db")
			store, err := OpenStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			if err := store.CreateUser("admin", "hash", "admin"); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(tc.query); err != nil {
				t.Fatal(err)
			}
			if err := validateBackupDatabase(path); err == nil {
				t.Fatal("backup with invalid user data must be rejected")
			}
		})
	}
}

func TestValidateBackupDatabaseAcceptsValidUserRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valid-user.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.CreateUser("admin", "bcrypt-hash", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := validateBackupDatabase(path); err != nil {
		t.Fatalf("valid backup user record rejected: %v", err)
	}
}
