package app

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

type App struct {
	cfg      Config
	store    *Store
	jwtKey   []byte
	configMu sync.Mutex
}

func New(cfg Config) (*App, error) {
	st, err := OpenStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}

	secret := strings.TrimSpace(cfg.JWTSecret)
	if secret == "" {
		settings, err := st.GetSettings()
		if err != nil {
			return nil, err
		}
		secret = strings.TrimSpace(settings["jwt_secret"])
		if secret == "" {
			secret, err = randomHex(32)
			if err != nil {
				return nil, fmt.Errorf("generate JWT secret: %w", err)
			}
			if _, err := st.CreateSettingIfAbsent("jwt_secret", secret); err != nil {
				return nil, err
			}
			settings, err = st.GetSettings()
			if err != nil {
				return nil, err
			}
			secret = strings.TrimSpace(settings["jwt_secret"])
			if secret == "" {
				return nil, fmt.Errorf("JWT secret persistence failed")
			}
		}
	}
	cfg.JWTSecret = secret

	a := &App{cfg: cfg, store: st, jwtKey: []byte(secret)}
	if err := a.ensureAdmin(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(cfg.ConfigPath); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.ConfigPath), 0o700); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *App) ensureAdmin() error {
	admins, err := a.store.CountEnabledAdmins()
	if err != nil {
		return err
	}
	if admins > 0 {
		return nil
	}
	users, err := a.store.CountUsers()
	if err != nil {
		return err
	}
	if users > 0 {
		return fmt.Errorf("database contains users but no enabled administrator; restore a valid backup or repair the administrator account")
	}
	pass := strings.TrimSpace(a.cfg.AdminPass)
	if len(pass) < minAdminPasswordLength {
		return fmt.Errorf("S5M_ADMIN_PASSWORD must be set to at least 12 characters for first-time initialization")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return a.store.CreateUser(a.cfg.AdminUser, string(h), "admin")
}

func (a *App) Router(static fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/v1/auth/login", a.handleLogin)
	mux.HandleFunc("GET /api/v1/subscribe", a.handleSubscribe)

	authed := map[string]http.HandlerFunc{
		"GET /api/v1/auth/me":                    a.handleMe,
		"PUT /api/v1/auth/password":              a.handlePassword,
		"GET /api/v1/settings":                   a.handleGetSettings,
		"PUT /api/v1/settings":                   a.handleUpdateSettings,
		"POST /api/v1/subscription/token/rotate": a.handleRotateSubscriptionToken,
		"GET /api/v1/proxies":                    a.handleListProxies,
		"POST /api/v1/proxies":                   a.handleCreateProxy,
		"POST /api/v1/proxies/import":            a.handleImportProxies,
		"PUT /api/v1/proxies/{id}":               a.handleUpdateProxy,
		"DELETE /api/v1/proxies/{id}":            a.handleDeleteProxy,
		"GET /api/v1/config/preview":             a.handlePreview,
		"POST /api/v1/config/save":               a.handleSaveConfig,
		"POST /api/v1/config/publish":            a.handlePublish,
		"GET /api/v1/monitor/overview":           a.handleOverview,
		"GET /api/v1/monitor/traffic":            a.handleMonitorTraffic,
		"GET /api/v1/logs":                       a.handleGetLogs,
		"GET /api/v1/backup":                     a.handleDownloadBackup,
		"POST /api/v1/restore":                   a.handleRestoreBackup,
	}
	for pattern, handler := range authed {
		mux.HandleFunc(pattern, a.auth(handler))
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	mux.Handle("/", http.FileServer(http.FS(static)))
	return withRecover(mux)
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if e := recover(); e != nil {
				slog.Error("系统发生 Panic 崩溃", "error", e, "path", r.URL.Path)
				writeErr(w, http.StatusInternalServerError, "服务器内部错误")
			}
		}()
		sw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.status >= http.StatusBadRequest {
			slog.Warn("HTTP 请求异常", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ip", r.RemoteAddr)
		}
	})
}
