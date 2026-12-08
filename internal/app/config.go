package app

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
)

const minAdminPasswordLength = 12

type Config struct {
	Addr             string
	DBPath           string
	ConfigPath       string
	BackupDir        string
	JWTSecret        string
	AdminUser        string
	AdminPass        string
	MihomoAPI        string
	MihomoSecret     string
	MihomoConfigPath string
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
	// All S5M data paths share one directory by default. Individual legacy
	// environment variables remain supported as explicit overrides.
	dataDir := filepath.Clean(env("S5M_DATA_DIR", "/data"))
	return Config{
		Addr:             env("S5M_ADDR", ":8081"),
		DBPath:           env("S5M_DB", filepath.Join(dataDir, "s5m.db")),
		ConfigPath:       env("S5M_CONFIG", filepath.Join(dataDir, "config.yaml")),
		BackupDir:        env("S5M_BACKUP", filepath.Join(dataDir, "backups")),
		JWTSecret:        env("S5M_JWT_SECRET", ""),
		AdminUser:        env("S5M_ADMIN_USER", "admin"),
		AdminPass:        env("S5M_ADMIN_PASSWORD", ""),
		MihomoAPI:        env("MIHOMO_API", "http://127.0.0.1:9090"),
		MihomoSecret:     env("MIHOMO_SECRET", ""),
		MihomoConfigPath: env("MIHOMO_CONFIG_PATH", filepath.Join(dataDir, "config.yaml")),
	}
}
