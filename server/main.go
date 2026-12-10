package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"sync-center/server/api"
	"sync-center/server/app"
	"sync-center/server/config"
	"sync-center/server/i18n"
)

// version 是构建时注入的版本号（`-ldflags "-X main.version=..."`），本地直接构建保持 dev。
var version = "dev"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config", "error", err)
		os.Exit(1)
	}
	// 口令与签名密钥不留给子进程
	os.Unsetenv("ADMIN_PASSWORD")
	os.Unsetenv("SESSION_SIGNING_KEY")
	os.Unsetenv("READYZ_TOKEN")

	messages, err := i18n.Load()
	if err != nil {
		logger.Error("load i18n", "error", err)
		os.Exit(1)
	}

	st, err := app.Open(cfg.DataDir)
	if err != nil {
		logger.Error("open data dir", "error", err)
		os.Exit(1)
	}
	st.SetRetain(cfg.Retain)

	if cfg.GCInterval > 0 {
		go gcLoop(st, cfg.GCInterval, logger)
	} else {
		logger.Warn("automatic garbage collection is disabled", "hint", "trigger it from the panel")
	}

	handler := api.New(cfg, st, frontend(), logger, messages)
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	servers := []*http.Server{newServer(addr, handler.Handler())}
	adminAddr := ""
	if cfg.AdminEnabled() {
		adminAddr = net.JoinHostPort(cfg.AdminHost, strconv.Itoa(cfg.AdminPort))
		servers = append(servers, newServer(adminAddr, handler.AdminHandler()))
	}

	failures := make(chan error, len(servers))
	for _, httpServer := range servers {
		go func() { failures <- httpServer.ListenAndServe() }()
	}
	logger.Info("server started",
		"version", version,
		"addr", addr,
		"admin_addr", adminAddr,
		"data_dir", cfg.DataDir,
		"start_at", time.Now().Format(time.RFC3339),
	)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-failures:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("listen", "error", err)
			os.Exit(1)
		}
	case received := <-signals:
		signal.Stop(signals)
		logger.Info("shutdown signal received", "signal", received.String())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, httpServer := range servers {
			if err := httpServer.Shutdown(ctx); err != nil {
				logger.Error("shutdown", "error", err)
				os.Exit(254)
			}
		}
	}
	if err := st.Close(); err != nil {
		logger.Error("close data", "error", err)
		os.Exit(255)
	}
	logger.Info("server shutdown", "stop_at", time.Now().Format(time.RFC3339))
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

func gcLoop(st *app.Store, interval time.Duration, logger *slog.Logger) {
	collect := func() {
		started := time.Now()
		removed, err := st.Garbage(time.Hour)
		if err != nil {
			logger.Error("collect garbage", "error", err)
			return
		}
		logger.Info("garbage collected", "removed", removed, "duration_ms", time.Since(started).Milliseconds())
	}
	collect()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		collect()
	}
}
