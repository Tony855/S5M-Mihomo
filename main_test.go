package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteInitialConfigCreatesPrivateDurableFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.yaml")

	if err := writeInitialConfig(path, []byte("mode: rule\n")); err != nil {
		t.Fatalf("writeInitialConfig: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "mode: rule\n" {
		t.Fatalf("unexpected config contents %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}
	temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".s5m-init-config-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temps) != 0 {
		t.Fatalf("temporary files left behind: %#v", temps)
	}
}

func TestWriteInitialConfigAtomicallyReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(target, []byte("do-not-overwrite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if err := writeInitialConfig(path, []byte("safe-config")); err != nil {
		t.Fatalf("writeInitialConfig: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "safe-config" {
		t.Fatalf("unexpected config contents %q", got)
	}
	targetContents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(targetContents) != "do-not-overwrite" {
		t.Fatalf("symlink target was modified: %q", targetContents)
	}
}

func TestEmbeddedAdminPageExportsConfigurationActions(t *testing.T) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	if !strings.Contains(source, "</div>\n      <div v-if=\"page === 'system'\">") {
		t.Fatal("system maintenance page must be a sibling of, not nested inside, the config page")
	}
	for _, action := range []string{"loadConfig, publishConfig", "@click=\"loadConfig\"", "@click=\"publishConfig\"", "source_cidr: '0.0.0.0/0', enabled: true"} {
		if !strings.Contains(source, action) {
			t.Errorf("admin page is missing configuration action binding %q", action)
		}
	}
}

func TestAdminSystemPageExposesOperationalActions(t *testing.T) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, action := range []string{
		"index=\"system\"",
		"@click=\"loadLogs\"",
		"@click=\"downloadBackup\"",
		"@click=\"restoreBackup\"",
		"@click=\"changePassword\"",
		"'/api/v1/logs",
		"'/api/v1/backup'",
		"'/api/v1/restore'",
		"'/api/v1/auth/password'",
	} {
		if !strings.Contains(source, action) {
			t.Errorf("admin system page is missing action contract %q", action)
		}
	}
	for _, removed := range []string{"rollbackVersion", "configVersions", "/api/v1/config/versions", "/api/v1/config/rollback"} {
		if strings.Contains(source, removed) {
			t.Errorf("admin system page must not expose removed config history feature %q", removed)
		}
	}
}
