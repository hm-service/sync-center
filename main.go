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

	"sync-center/api"
	"sync-center/app"
	"sync-center/core"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// gc 只碰数据目录，不加载 namespace 配置与面板密钥
	if len(os.Args) > 1 {
		if os.Args[1] != "gc" {
			logger.Error("unknown command", "command", os.Args[1], "usage", "gc")
			os.Exit(1)
		}
		data, err := app.OpenData(core.DataDirFromEnv())
		if err != nil {
			logger.Error("open data dir", "error", err)
			os.Exit(1)
		}
		removed, err := data.CollectGarbage(app.GarbageGrace)
		if err != nil {
			logger.Error("collect garbage", "error", err)
			os.Exit(1)
		}
		logger.Info("garbage collected", "removed", removed)
		return
	}

	config, err := core.LoadConfig()
	if err != nil {
		logger.Error("load config", "error", err)
		os.Exit(1)
	}
	time.Local = config.Location
	os.Unsetenv("READYZ_TOKEN")
	os.Unsetenv("AUTH_TOKEN")
	os.Unsetenv("SESSION_SIGNING_KEY")
	os.Unsetenv("GC_TOKEN")
	if !config.GCEnabled() {
		logger.Info("gc api disabled", "reason", "GC_TOKEN is empty")
	}
	if config.GCInterval == 0 && !config.GCEnabled() {
		// 自动与 HTTP 手动回收都没开，blob 只会涨；让运维在日志里看到，而不是等磁盘满
		logger.Warn("garbage collection is disabled", "reason", "GC_INTERVAL=0 and GC_TOKEN is empty: only the gc subcommand can collect")
	}

	application, err := app.New(config)
	if err != nil {
		logger.Error("start application", "error", err)
		os.Exit(1)
	}

	if config.GCInterval > 0 {
		go runGarbageCollector(application.Data, config.GCInterval, logger)
	}

	addr := net.JoinHostPort(config.Host, strconv.Itoa(config.Port))
	handler := api.New(application, frontendFS(), logger)
	servers := []*http.Server{newServer(addr, handler.Handler())}
	adminAddr := ""
	if config.AdminEnabled() {
		adminAddr = net.JoinHostPort(config.AdminHost, strconv.Itoa(config.AdminPort))
		servers = append(servers, newServer(adminAddr, handler.AdminHandler()))
	}

	failures := make(chan error, len(servers))
	for _, httpServer := range servers {
		go func() { failures <- httpServer.ListenAndServe() }()
	}
	logger.Info("server started",
		"addr", addr,
		"admin_addr", adminAddr,
		"data_dir", config.DataDir,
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

// runGarbageCollector 启动时先清理一次，之后按间隔重复。
// 清理持写锁，期间的请求排队等待，通常只有毫秒级。
func runGarbageCollector(data *app.Data, interval time.Duration, logger *slog.Logger) {
	collect := func() {
		started := time.Now()
		removed, ran, err := data.TryCollectGarbage(app.GarbageGrace)
		if err != nil {
			logger.Error("collect garbage", "error", err)
			return
		}
		if !ran {
			// 上一轮还没跑完、API 正在回收，或有请求正持读锁：跳过本轮，下一轮再来
			logger.Warn("garbage collection skipped", "reason", "another collection is running or a request holds the read lock")
			return
		}
		logger.Info("garbage collected",
			"removed", removed,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	}
	collect()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		collect()
	}
}
