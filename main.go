package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Tony855/S5M-Mihomo/internal/app"
)

//go:embed web
var webFS embed.FS

func writeInitialConfig(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".s5m-init-config-*")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set temporary config permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temporary config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("publish initial config: %w", err)
	}

	dirFile, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open config directory for sync: %w", err)
	}
	defer dirFile.Close()
	if err := dirFile.Sync(); err != nil {
		return fmt.Errorf("sync config directory: %w", err)
	}
	return nil
}

func main() {
	logger := slog.New(slog.NewTextHandler(io.MultiWriter(os.Stdout, app.LogWriter()), &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg := app.LoadEnv()
	if err := app.ValidateTrustedProxyCIDRs(cfg.TrustedProxyCIDRs); err != nil {
		logger.Error("invalid trusted proxy configuration", "err", err)
		os.Exit(1)
	}
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	a, err := app.New(cfg)
	if err != nil {
		logger.Error("initialize failed", "err", err)
		os.Exit(1)
	}

	if command == "init-config" {
		if _, err := os.Stat(cfg.ConfigPath); err == nil {
			logger.Info("existing Mihomo config preserved")
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			logger.Error("stat config", "err", err)
			os.Exit(1)
		}

		yml, err := a.BuildConfig()
		if err != nil {
			logger.Error("build initial config", "err", err)
			os.Exit(1)
		}
		if err := writeInitialConfig(cfg.ConfigPath, []byte(yml)); err != nil {
			logger.Error("write initial config", "err", err)
			os.Exit(1)
		}
		logger.Info("initial Mihomo config created")
		return
	}

	if command != "serve" {
		logger.Error("unknown command", "command", command)
		os.Exit(2)
	}

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		logger.Error("load web assets", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           a.Router(static),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("HTTP shutdown failed", "err", err)
		}
	}()

	logger.Info("S5M-Mihomo admin server started", "addr", cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("HTTP server stopped", "err", err)
		os.Exit(1)
	}
}
