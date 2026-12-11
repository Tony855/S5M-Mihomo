package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestListProxiesRejectsCorruptExtraJSON(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/store.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	_, err = store.db.Exec(`INSERT INTO proxies(name,mode,type,server,port,source_cidr,config_json,enabled) VALUES(?,?,?,?,?,?,?,?)`,
		"broken", "proxy", "socks5", "192.0.2.1", 1080, "0.0.0.0/0", "{invalid", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListProxies(); err == nil {
		t.Fatal("ListProxies accepted malformed config_json")
	}
}

func TestCreateProxyRejectsUnmarshalableExtra(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/store.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	p := &Proxy{
		Name: "bad", Mode: "proxy", Type: "socks5", Server: "192.0.2.2",
		Port: 1080, SourceCIDR: "0.0.0.0/0", Enabled: true,
		Extra: map[string]any{"unsupported": make(chan int)},
	}
	if err := store.CreateProxy(p); err == nil {
		t.Fatal("CreateProxy accepted unmarshalable extra config")
	}
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM proxies").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("invalid proxy was persisted: count=%d", count)
	}
}

func TestUpdateAndDeleteProxyReportMissingRows(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/store.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	p := &Proxy{
		ID: 999, Name: "missing", Mode: "proxy", Type: "socks5", Server: "192.0.2.3",
		Port: 1080, SourceCIDR: "0.0.0.0/0", Enabled: true, Extra: map[string]any{},
	}
	if err := store.UpdateProxy(p); err != sql.ErrNoRows {
		t.Fatalf("UpdateProxy error = %v, want sql.ErrNoRows", err)
	}
	if err := store.DeleteProxy(999); err != sql.ErrNoRows {
		t.Fatalf("DeleteProxy error = %v, want sql.ErrNoRows", err)
	}
}

func TestOpenStoreRemovesLegacyConfigVersionHistory(t *testing.T) {
	path := t.TempDir() + "/legacy.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE config_versions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version INTEGER NOT NULL UNIQUE,
		sha256 TEXT NOT NULL,
		yaml_text TEXT NOT NULL,
		status TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='config_versions'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("legacy config_versions table was not removed")
	}
}

func TestOpenStoreRemovesLegacyAgentDataAndPreservesCoreRecords(t *testing.T) {
	path := t.TempDir() + "/legacy-agent.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacySchema := `
CREATE TABLE users(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 username TEXT NOT NULL UNIQUE,
 password_hash TEXT NOT NULL,
 role TEXT NOT NULL DEFAULT 'admin',
 enabled INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE proxies(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 name TEXT NOT NULL UNIQUE,
 mode TEXT NOT NULL DEFAULT 'proxy',
 type TEXT NOT NULL,
 server TEXT NOT NULL,
 port INTEGER NOT NULL,
 source_cidr TEXT NOT NULL DEFAULT '0.0.0.0/0',
 config_json TEXT NOT NULL DEFAULT '{}',
 enabled INTEGER NOT NULL DEFAULT 1,
 machine_code TEXT
);
CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE node_configs(id INTEGER PRIMARY KEY, config TEXT);
CREATE TABLE instances(id INTEGER PRIMARY KEY, endpoint TEXT);
INSERT INTO users(username,password_hash,role,enabled)
 VALUES('admin','preserved-password-hash','admin',1);
INSERT INTO proxies(name,mode,type,server,port,source_cidr,config_json,enabled,machine_code)
 VALUES('kept-node','proxy','socks5','192.0.2.55',1080,'0.0.0.0/0','{"username":"kept"}',1,'legacy-machine');
INSERT INTO settings(key,value) VALUES
 ('tun_enable','false'),
 ('agent_token','must-be-removed'),
 ('agent_endpoint','must-also-be-removed');
INSERT INTO node_configs(config) VALUES('obsolete');
INSERT INTO instances(endpoint) VALUES('obsolete');
`
	if _, err := db.Exec(legacySchema); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	user, err := store.UserByUsername("admin")
	if err != nil {
		t.Fatal(err)
	}
	if user.PasswordHash != "preserved-password-hash" || user.Role != "admin" || !user.Enabled {
		t.Fatalf("core administrator data changed during migration: %#v", user)
	}

	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 1 || proxies[0].Name != "kept-node" || proxies[0].Server != "192.0.2.55" ||
		proxies[0].Extra["username"] != "kept" || !proxies[0].Enabled {
		t.Fatalf("core proxy data changed during migration: %#v", proxies)
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["tun_enable"] != "false" {
		t.Fatalf("valid runtime setting was not preserved: %#v", settings)
	}
	for _, key := range []string{"agent_token", "agent_endpoint"} {
		if _, exists := settings[key]; exists {
			t.Fatalf("obsolete Agent setting %q survived migration", key)
		}
	}

	for _, table := range []string{"node_configs", "instances"} {
		var count int
		if err := store.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("obsolete Agent table %q survived migration", table)
		}
	}
	var machineCodeColumns int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('proxies') WHERE name='machine_code'").Scan(&machineCodeColumns); err != nil {
		t.Fatal(err)
	}
	if machineCodeColumns != 0 {
		t.Fatal("obsolete machine_code column survived migration")
	}
}


func TestOpenStoreEscapesSQLiteURIPathCharacters(t *testing.T) {
	for _, name := range []string{"store?name.db", "store#name.db", "store%name.db"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			store, err := OpenStore(path)
			if err != nil {
				t.Fatalf("OpenStore(%q): %v", path, err)
			}
			if err := store.UpdateSettings(map[string]string{"path-test": "persisted"}); err != nil {
				_ = store.db.Close()
				t.Fatal(err)
			}
			if err := store.db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("database was not created at the exact configured path: %v", err)
			}

			reopened, err := OpenStore(path)
			if err != nil {
				t.Fatalf("reopen configured database path: %v", err)
			}
			defer reopened.db.Close()
			settings, err := reopened.GetSettings()
			if err != nil {
				t.Fatal(err)
			}
			if settings["path-test"] != "persisted" {
				t.Fatalf("configured database path did not preserve data: %#v", settings)
			}
		})
	}
}
