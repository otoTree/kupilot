package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/process"
	"github.com/kubepilot/kubepilot/internal/releaseworker"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := config.LoadWorker()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("configure Worker database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		log.Error("connect Worker database", "error", err)
		os.Exit(1)
	}
	store := &platform.Store{DB: db}
	worker := releaseworker.Worker{Queue: store, WorkerID: cfg.WorkerID, LeaseTTL: cfg.LeaseTTL, CommandTTL: cfg.CommandTTL, PollInterval: cfg.PollInterval, ErrorBackoff: cfg.ErrorBackoff, Log: log}
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	go func() {
		if runErr := <-done; runErr != nil && !errors.Is(runErr, context.Canceled) {
			log.Error("Release Worker stopped", "error", runErr)
			stop()
		}
	}()
	log.Info("Release Worker runtime started", "worker_id", cfg.WorkerID, "poll_interval", cfg.PollInterval.String())
	if err = process.ServeContext(ctx, "worker", cfg.Address); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("Worker health server failed", "error", err)
		os.Exit(1)
	}
}
