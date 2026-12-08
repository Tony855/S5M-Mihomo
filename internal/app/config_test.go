package app

import (
	"path/filepath"
	"testing"
)

func TestLoadEnvDerivesPrivatePathsFromDataRoot(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "s5m-data")
	t.Setenv("S5M_DATA_DIR", dataDir)
	for _, key := range []string{"S5M_DB", "S5M_CONFIG", "S5M_BACKUP", "MIHOMO_CONFIG_PATH"} {
		t.Setenv(key, "")
	}
	t.Setenv("S5M_ADDR", "")

	cfg := LoadEnv()
	if cfg.Addr != ":8081" {
		t.Fatalf("expected unprivileged listener :8081, got %q", cfg.Addr)
	}
	if cfg.DBPath != filepath.Join(dataDir, "s5m.db") {
		t.Fatalf("unexpected DB path %q", cfg.DBPath)
	}
	if cfg.ConfigPath != filepath.Join(dataDir, "config.yaml") {
		t.Fatalf("unexpected config path %q", cfg.ConfigPath)
	}
	if cfg.BackupDir != filepath.Join(dataDir, "backups") {
		t.Fatalf("unexpected backup path %q", cfg.BackupDir)
	}
	if cfg.MihomoConfigPath != cfg.ConfigPath {
		t.Fatalf("Mihomo reload path must default to generated config path: %q != %q", cfg.MihomoConfigPath, cfg.ConfigPath)
	}
}

func TestLoadEnvUsesMihomoConfigOverrideAsGeneratedConfigDefault(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "s5m-data")
	customConfig := filepath.Join(dataDir, "custom.yaml")
	t.Setenv("S5M_DATA_DIR", dataDir)
	t.Setenv("S5M_DB", "")
	t.Setenv("S5M_CONFIG", "")
	t.Setenv("S5M_BACKUP", "")
	t.Setenv("MIHOMO_CONFIG_PATH", customConfig)

	cfg := LoadEnv()
	if cfg.ConfigPath != customConfig || cfg.MihomoConfigPath != customConfig {
		t.Fatalf("Mihomo config override must be the generated config path: %#v", cfg)
	}
}


func TestLoadEnvReadsTrustedProxyCIDRs(t *testing.T) {
	t.Setenv("S5M_TRUSTED_PROXIES", "127.0.0.1/32,10.20.0.0/16")
	cfg := LoadEnv()
	if cfg.TrustedProxyCIDRs != "127.0.0.1/32,10.20.0.0/16" {
		t.Fatalf("unexpected trusted proxy CIDRs %q", cfg.TrustedProxyCIDRs)
	}
}
