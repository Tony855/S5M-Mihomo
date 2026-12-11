package app

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const minAdminPasswordLength = 12

type trafficState struct {
	mu       sync.Mutex
	lastUp   uint64
	lastDown uint64
	lastAt   time.Time
}

type Config struct {
	Addr              string
	DBPath            string
	ConfigPath        string
	BackupDir         string
	JWTSecret         string
	AdminUser         string
	AdminPass         string
	MihomoAPI         string
	MihomoSecret      string
	MihomoConfigPath  string
	TrustedProxyCIDRs string

	trafficState *trafficState

	// Optional test seams; nil keeps production Mihomo behavior unchanged.
	validateConfig func(configDir, candidate string) error
	reloadConfig   func() error
	syncConfigDir  func(dir string) error
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func LoadEnv() Config {
	dataDir := filepath.Clean(env("S5M_DATA_DIR", "/data"))
	dbPath := env("S5M_DB", filepath.Join(dataDir, "s5m.db"))
	configPath := env("S5M_CONFIG", env("MIHOMO_CONFIG_PATH", filepath.Join(dataDir, "config.yaml")))
	backupDir := env("S5M_BACKUP", filepath.Join(dataDir, "backups"))
	return Config{
		Addr:              env("S5M_ADDR", ":8081"),
		DBPath:            dbPath,
		ConfigPath:        configPath,
		BackupDir:         backupDir,
		JWTSecret:         env("S5M_JWT_SECRET", ""),
		AdminUser:         env("S5M_ADMIN_USER", "admin"),
		AdminPass:         env("S5M_ADMIN_PASSWORD", ""),
		MihomoAPI:         env("MIHOMO_API", "http://127.0.0.1:9090"),
		MihomoSecret:      env("MIHOMO_SECRET", ""),
		MihomoConfigPath:  env("MIHOMO_CONFIG_PATH", configPath),
		TrustedProxyCIDRs: env("S5M_TRUSTED_PROXIES", ""),
		trafficState:      &trafficState{},
	}
}
