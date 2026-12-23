package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	desktop := len(os.Args) == 2 && os.Args[1] == "--desktop"
	output := os.Stdout
	if desktop {
		output = os.Stderr
	}
	logger := slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: level}))

	input := bufio.NewReader(os.Stdin)
	if desktop && os.Getenv("LOGSENTINEL_SESSION_KEY_PIPE") == "1" {
		raw, readErr := input.ReadString('\n')
		key, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
		if readErr != nil || decodeErr != nil || len(key) == 0 {
			logger.Error("missing desktop key")
			return
		}
		cfg.EncryptionKey = string(key)
	}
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
	var notif notifier.Notifier = notifier.NewNoopNotifier(logger)
	var events desktopEvents
	if desktop {
		events = make(desktopEvents, 64)
		notif = events
	}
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

	var listener net.Listener
	if desktop {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			logger.Error("desktop listener", "err", err)
			return
		}
		token := newSession()
		httpServer.Handler = privateHandler(apiServer.DesktopHandler(), listener.Addr().String(), token)
		httpServer.BaseContext = func(net.Listener) context.Context { return ctx }
		go desktopSession(ctx, stop, input, os.Stdout, listener.Addr().String(), token, store, sched, events)
	}
	done := make(chan struct{})
	go func() { defer close(done); sched.Start(ctx) }()

	go func() {
		addr := cfg.Addr
		if desktop {
			addr = listener.Addr().String()
		}
		logger.Info("LogSentinel server listening", "addr", addr, "db", cfg.DBPath)
		serve := httpServer.ListenAndServe
		if desktop {
			serve = func() error { return httpServer.Serve(listener) }
		}
		if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
	if desktop {
		select {
		case <-done:
		case <-shutdownCtx.Done():
		}
	}
}
