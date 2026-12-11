package app

import (
	"errors"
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
	app, _, configPath := newConfigLifecycleTestApp(t,
		func(string, string) error { return validationErr },
		func() error { reloadCalls++; return nil },
	)
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)

	if err := app.Publish(); !errors.Is(err, validationErr) {
		t.Fatalf("Publish() error = %v, want validation error", err)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("candidate validation changed current config: got %q want %q", got, oldConfig)
	}
	if reloadCalls != 0 {
		t.Fatalf("validation failure must not reload Mihomo; calls=%d", reloadCalls)
	}
}

func TestPublishReloadFailureRestoresAndReloadsPreviousConfig(t *testing.T) {
	calls := 0
	app, _, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		if calls == 1 {
			return errors.New("new config reload failed")
		}
		return nil
	})
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)

	err := app.Publish()
	if err == nil || !strings.Contains(err.Error(), "已恢复旧配置") {
		t.Fatalf("Publish() error = %v, want restored-config error", err)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("old config was not restored: got %q want %q", got, oldConfig)
	}
	if calls != 2 {
		t.Fatalf("expected failed new reload plus successful old reload, got %d calls", calls)
	}
}

func TestPublishReloadFailureWithoutPreviousConfigRemovesCandidate(t *testing.T) {
	calls := 0
	app, _, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		calls++
		return errors.New("mihomo unavailable")
	})
	if err := app.Publish(); err == nil || !strings.Contains(err.Error(), "不存在旧配置可恢复") {
		t.Fatalf("Publish() error = %v, want no-previous-config error", err)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("failed first publish must remove candidate config; stat err=%v", err)
	}
	if calls != 1 {
		t.Fatalf("first publish failure should attempt one reload, got %d", calls)
	}
}

func TestPublishDoesNotPersistConfigHistoryOrYAMLSnapshots(t *testing.T) {
	app, _, configPath := newConfigLifecycleTestApp(t, nil, func() error { return nil })
	if err := app.Publish(); err != nil {
		t.Fatalf("Publish() failed: %v", err)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("published config missing: %v", err)
	}
	if _, err := os.Stat(app.cfg.BackupDir); !os.IsNotExist(err) {
		t.Fatalf("publishing config must not create YAML history backup directory; stat err=%v", err)
	}
}

func TestPublishDirectorySyncFailureRestoresPreviousConfigBeforeReload(t *testing.T) {
	syncCalls, reloadCalls := 0, 0
	app, _, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		reloadCalls++
		return nil
	})
	app.cfg.syncConfigDir = func(string) error {
		syncCalls++
		if syncCalls == 1 {
			return errors.New("directory sync failed")
		}
		return nil
	}
	const oldConfig = "mixed-port: 7891\n"
	writeLifecycleConfig(t, configPath, oldConfig)

	err := app.Publish()
	if err == nil || !strings.Contains(err.Error(), "同步配置目录失败") {
		t.Fatalf("Publish() error = %v, want directory sync failure", err)
	}
	if got := readLifecycleConfig(t, configPath); got != oldConfig {
		t.Fatalf("directory sync failure must restore old config: got %q want %q", got, oldConfig)
	}
	if reloadCalls != 0 {
		t.Fatalf("Mihomo must not reload before directory durability is confirmed; calls=%d", reloadCalls)
	}
	if syncCalls != 1 {
		t.Fatalf("expected one failed publish directory sync, got %d", syncCalls)
	}
}

func TestPublishFirstConfigDirectorySyncFailureRemovesCandidate(t *testing.T) {
	syncCalls, reloadCalls := 0, 0
	app, _, configPath := newConfigLifecycleTestApp(t, nil, func() error {
		reloadCalls++
		return nil
	})
	app.cfg.syncConfigDir = func(string) error {
		syncCalls++
		if syncCalls == 1 {
			return errors.New("directory sync failed")
		}
		return nil
	}

	err := app.Publish()
	if err == nil || !strings.Contains(err.Error(), "同步配置目录失败") {
		t.Fatalf("Publish() error = %v, want directory sync failure", err)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("failed first publish must remove candidate config; stat err=%v", statErr)
	}
	if reloadCalls != 0 {
		t.Fatalf("Mihomo must not reload a non-durable first config; calls=%d", reloadCalls)
	}
	if syncCalls != 2 {
		t.Fatalf("expected failed publish sync plus cleanup sync, got %d", syncCalls)
	}
}
