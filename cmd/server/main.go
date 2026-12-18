package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"logsentinel/internal/api"
	"logsentinel/internal/codex"
	"logsentinel/internal/config"
	"logsentinel/internal/crypto"
	"logsentinel/internal/cursorcli"
	"logsentinel/internal/notifier"
	"logsentinel/internal/repo"
	"logsentinel/internal/storage"
	"logsentinel/internal/worker"
	"logsentinel/web"
)

func main() {
	cfg := config.Load()

	level := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	box, err := crypto.NewBox(cfg.EncryptionKey, cfg.DataDir)
	if err != nil {
		logger.Error("init crypto box failed", "err", err)
		os.Exit(1)
	}

	store, err := storage.Open(cfg.DBPath, box)
	if err != nil {
		logger.Error("open storage failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	repoMgr := repo.NewManager(cfg.ReposDir)
	notif := notifier.NewNoopNotifier(logger)
	sched := worker.NewScheduler(store, repoMgr, notif, logger)

	webFS, err := web.DistFS()
	if err != nil {
		logger.Warn("embedded web UI not available", "err", err)
	}

	apiServer := api.NewServer(store, repoMgr, sched, logger, webFS)
	apiServer.SetCodex(codex.New(cfg.CodexBin, cfg.CodexHome))
	apiServer.SetCursor(cursorcli.New(cfg.CursorBin, cfg.CursorHome))

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go sched.Start(ctx)

	go func() {
		logger.Info("LogSentinel server listening", "addr", cfg.Addr, "db", cfg.DBPath)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown error", "err", err)
	}
}
