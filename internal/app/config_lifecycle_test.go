package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newConfigLifecycleTestApp(t *testing.T, validate func(string, string) error, reload func() error) (*App, *Store, string) {
	t.Helper()
	root := t.TempDir()
	if validate == nil {
		validate = func(string, string) error { return nil }
	}
	store, err := OpenStore(filepath.Join(root, "s5m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.db.Close() })
	configPath := filepath.Join(root, "config.yaml")
	app := &App{
		cfg: Config{
			ConfigPath:     configPath,
			BackupDir:      filepath.Join(root, "backups"),
			validateConfig: validate,
			reloadConfig:   reload,
		},
		store: store,
	}
	return app, store, configPath
}

func writeLifecycleConfig(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readLifecycleConfig(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPublishValidationFailurePreservesCurrentConfig(t *testing.T) {
	validationErr := errors.New("candidate rejected")
	reloadCalls := 0
	app, store, configPath := newConfigLifecycleTestApp(t,
		func(string, string) error { return validationErr },
		func() error { reloadCalls++; return nil },
	)
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)

	if _, err := app.Publish(); !errors.Is(err, validationErr) {
		t.Fatalf("Publish() error = %v, want validation error", err)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("candidate validation changed current config: got %q want %q", got, oldConfig)
	}
	versions, err := store.ListVersions(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 0 {
		t.Fatalf("validation failure must not create a version: %#v", versions)
	}
	if reloadCalls != 0 {
		t.Fatalf("validation failure must not reload Mihomo; calls=%d", reloadCalls)
	}
}

func TestPublishReloadFailureRestoresAndReloadsPreviousConfig(t *testing.T) {
	calls := 0
	app, store, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		if calls == 1 {
			return errors.New("new config reload failed")
		}
		return nil
	})
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)

	cv, err := app.Publish()
	if err == nil || !strings.Contains(err.Error(), "已恢复旧配置") {
		t.Fatalf("Publish() error = %v, want restored-config error", err)
	}
	if cv == nil || cv.Status != "published_reload_failed_rolled_back" {
		t.Fatalf("unexpected version status: %#v", cv)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("old config was not restored: got %q want %q", got, oldConfig)
	}
	if calls != 2 {
		t.Fatalf("expected failed new reload plus successful old reload, got %d calls", calls)
	}
	versions, err := store.ListVersions(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Status != cv.Status {
		t.Fatalf("failure status was not persisted: %#v", versions)
	}
}

func TestPublishReportsVersionStatusPersistenceFailure(t *testing.T) {
	calls := 0
	app, store, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		if calls == 1 {
			return errors.New("reload failed")
		}
		return nil
	})
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)
	if _, err := store.db.Exec(`CREATE TRIGGER block_version_status BEFORE UPDATE OF status ON config_versions BEGIN SELECT RAISE(FAIL, 'status write blocked'); END`); err != nil {
		t.Fatal(err)
	}

	cv, err := app.Publish()
	if err == nil || !strings.Contains(err.Error(), "status write blocked") {
		t.Fatalf("Publish() must report status persistence failure, got cv=%#v err=%v", cv, err)
	}
	if cv == nil || cv.Status != "published_reload_failed_rolled_back" {
		t.Fatalf("unexpected in-memory version status: %#v", cv)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("old config was not restored despite status write failure: got %q", got)
	}
}

func TestRollbackReloadFailureRestoresAndReloadsCurrentConfig(t *testing.T) {
	calls := 0
	app, store, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		if calls == 1 {
			return errors.New("historical config reload failed")
		}
		return nil
	})
	const currentConfig = "mixed-port: 7891\n"
	const historicalConfig = "mixed-port: 7890\n"
	writeLifecycleConfig(t, configPath, currentConfig)
	sum := sha256.Sum256([]byte(historicalConfig))
	if err := store.InsertVersion(1, fmt.Sprintf("%x", sum), historicalConfig, "published"); err != nil {
		t.Fatal(err)
	}

	cv, err := app.Rollback(1)
	if err == nil || !strings.Contains(err.Error(), "已恢复原配置") {
		t.Fatalf("Rollback() error = %v, want restored-current-config error", err)
	}
	if cv == nil || cv.Status != "rollback_failed_restored" {
		t.Fatalf("unexpected rollback status: %#v", cv)
	}
	if got := readLifecycleConfig(t, configPath); got != currentConfig {
		t.Fatalf("current config was not restored: got %q want %q", got, currentConfig)
	}
	if calls != 2 {
		t.Fatalf("expected failed rollback reload plus successful current reload, got %d calls", calls)
	}
	versions, err := store.ListVersions(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Status != cv.Status {
		t.Fatalf("rollback failure status was not persisted: %#v", versions)
	}
}

func TestRollbackReportsVersionStatusPersistenceFailure(t *testing.T) {
	calls := 0
	app, store, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		if calls == 1 {
			return errors.New("reload failed")
		}
		return nil
	})
	const currentConfig = "mixed-port: 7891\n"
	const historicalConfig = "mixed-port: 7890\n"
	writeLifecycleConfig(t, configPath, currentConfig)
	if err := store.InsertVersion(1, "historical-sha", historicalConfig, "published"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER block_version_status BEFORE UPDATE OF status ON config_versions BEGIN SELECT RAISE(FAIL, 'status write blocked'); END`); err != nil {
		t.Fatal(err)
	}

	cv, err := app.Rollback(1)
	if err == nil || !strings.Contains(err.Error(), "status write blocked") {
		t.Fatalf("Rollback() must report status persistence failure, got cv=%#v err=%v", cv, err)
	}
	if cv == nil || cv.Status != "rollback_failed_restored" {
		t.Fatalf("unexpected in-memory rollback status: %#v", cv)
	}
	if got := readLifecycleConfig(t, configPath); got != currentConfig {
		t.Fatalf("current config was not restored despite status write failure: got %q", got)
	}
}
