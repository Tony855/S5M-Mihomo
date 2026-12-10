package app

import (
	"database/sql"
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
