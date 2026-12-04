package main

import (
 "context"
 "embed"
 "errors"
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

func main() {
 logger:=slog.New(slog.NewTextHandler(os.Stdout,&slog.HandlerOptions{Level:slog.LevelInfo})); slog.SetDefault(logger)
 cfg:=app.LoadEnv(); command:="serve"; if len(os.Args)>1 { command=os.Args[1] }
 a,err:=app.New(cfg); if err!=nil { logger.Error("initialize failed","err",err); os.Exit(1) }
 if command=="init-config" { if _,err:=os.Stat(cfg.ConfigPath); err==nil { logger.Info("existing Mihomo config preserved"); return } else if !errors.Is(err,os.ErrNotExist) { logger.Error("stat config","err",err); os.Exit(1) }; yml,err:=a.BuildConfig(); if err!=nil { logger.Error("build initial config","err",err); os.Exit(1) }; if err:=os.MkdirAll(filepath.Dir(cfg.ConfigPath),0700); err!=nil { logger.Error("mkdir data","err",err); os.Exit(1) }; tmp:=cfg.ConfigPath+".tmp"; if err:=os.WriteFile(tmp,[]byte(yml),0600); err!=nil { logger.Error("write config","err",err); os.Exit(1) }; if err:=os.Rename(tmp,cfg.ConfigPath); err!=nil { logger.Error("publish config","err",err); os.Exit(1) }; logger.Info("initial Mihomo config created"); return }
 if command!="serve" { logger.Error("unknown command","command",command); os.Exit(2) }
 static,err:=fs.Sub(webFS,"web"); if err!=nil { logger.Error("load web assets","err",err); os.Exit(1) }
 ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM); defer stop()
 srv:=&http.Server{Addr:cfg.Addr,Handler:a.Router(static),ReadHeaderTimeout:10*time.Second,ReadTimeout:30*time.Second,WriteTimeout:60*time.Second,IdleTimeout:90*time.Second}
 go func(){ <-ctx.Done(); shutdownCtx,cancel:=context.WithTimeout(context.Background(),10*time.Second); defer cancel(); if err:=srv.Shutdown(shutdownCtx); err!=nil { logger.Error("HTTP shutdown failed","err",err) } }()
 logger.Info("S5M-Mihomo admin server started","addr",cfg.Addr); if err:=srv.ListenAndServe(); err!=nil && !errors.Is(err,http.ErrServerClosed) { logger.Error("HTTP server stopped","err",err); os.Exit(1) }
}
