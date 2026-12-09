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
	"github.com/kubepilot/kubepilot/internal/dnsworker"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/process"
	"github.com/kubepilot/kubepilot/internal/providers"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := config.LoadScheduler()
	if err := config.ValidateSchedulerSecurity(cfg); err != nil {
		log.Error("unsafe Scheduler runtime configuration", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("configure Scheduler database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		log.Error("connect Scheduler database", "error", err)
		os.Exit(1)
	}
	var provider providers.DNSProvider
	switch cfg.DNSMode {
	case "fake":
		provider = providers.NewFakeDNSProvider()
	case "alidns":
		if cfg.AliDNSAccessKeyID == "" || cfg.AliDNSAccessKeySecret == "" || cfg.AliDNSZone == "" {
			log.Error("AliDNS Scheduler configuration is incomplete")
			os.Exit(1)
		}
		managed := &providers.AliDNSProvider{Endpoint: cfg.AliDNSEndpoint, AccessKeyID: cfg.AliDNSAccessKeyID, AccessKeySecret: cfg.AliDNSAccessKeySecret, Zone: cfg.AliDNSZone}
		provider = &providers.RoutedDNSProvider{Managed: managed, ManagedZone: cfg.AliDNSZone}
	default:
		log.Error("production Scheduler requires fake or alidns DNS mode", "mode", cfg.DNSMode)
		os.Exit(1)
	}
	worker := dnsworker.Worker{Queue: &platform.Store{DB: db}, Provider: provider, WorkerID: cfg.WorkerID, GatewayTarget: cfg.GatewayTarget, LeaseTTL: cfg.LeaseTTL, PollInterval: cfg.PollInterval, ErrorBackoff: cfg.ErrorBackoff, Log: log}
	go func() {
		if runErr := worker.Run(ctx); runErr != nil && !errors.Is(runErr, context.Canceled) {
			log.Error("DNS Worker stopped", "error", runErr)
			stop()
		}
	}()
	log.Info("DNS Scheduler runtime started", "worker_id", cfg.WorkerID, "mode", cfg.DNSMode)
	if err = process.ServeContext(ctx, "scheduler", cfg.Address); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("Scheduler health server failed", "error", err)
		os.Exit(1)
	}
}
