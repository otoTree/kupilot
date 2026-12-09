package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/httpserver"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
	"github.com/redis/go-redis/v9"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := config.LoadAPI()
	if err := config.ValidateAPISecurity(cfg); err != nil {
		log.Error("unsafe API runtime configuration", "error", err)
		os.Exit(1)
	}
	db, err := pgxpool.New(context.Background(), cfg.DatabaseURL)
	if err != nil {
		log.Error("database pool configuration failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	cache := redis.NewClient(&redis.Options{Addr: cfg.RedisAddress, Password: cfg.RedisPassword})
	defer cache.Close()
	var agentCA *pki.Authority
	if cfg.AgentCACertFile != "" || cfg.AgentCAKeyFile != "" {
		if cfg.AgentCACertFile == "" || cfg.AgentCAKeyFile == "" {
			log.Error("both AGENT_CA_CERT_FILE and AGENT_CA_KEY_FILE are required")
			os.Exit(1)
		}
		certificatePEM, readErr := os.ReadFile(cfg.AgentCACertFile)
		if readErr != nil {
			log.Error("read Agent CA certificate", "error", readErr)
			os.Exit(1)
		}
		keyPEM, readErr := os.ReadFile(cfg.AgentCAKeyFile)
		if readErr != nil {
			log.Error("read Agent CA key", "error", readErr)
			os.Exit(1)
		}
		agentCA, err = pki.Load(certificatePEM, keyPEM)
		if err != nil {
			log.Error("load Agent CA", "error", err)
			os.Exit(1)
		}
	}
	store := &platform.Store{DB: db, Cache: cache, AgentCA: agentCA, ManagedDomainSuffix: cfg.ManagedDomainSuffix}
	if cfg.AuthMode == "dev" {
		store.DNS = providers.NewFakeDNSProvider()
	} else if cfg.AliDNSAccessKeyID != "" || cfg.AliDNSAccessKeySecret != "" || cfg.AliDNSZone != "" {
		if cfg.AliDNSAccessKeyID == "" || cfg.AliDNSAccessKeySecret == "" || cfg.AliDNSZone == "" {
			log.Error("AliDNS requires access key ID, access key secret and zone")
			os.Exit(1)
		}
		aliDNS := &providers.AliDNSProvider{Endpoint: cfg.AliDNSEndpoint, AccessKeyID: cfg.AliDNSAccessKeyID, AccessKeySecret: cfg.AliDNSAccessKeySecret, Zone: cfg.AliDNSZone}
		store.DNS = &providers.RoutedDNSProvider{Managed: aliDNS, ManagedZone: cfg.AliDNSZone}
	}
	authMiddleware := identity.Middleware
	if cfg.AuthMode == "oidc" {
		authenticator, err := identity.NewOIDCAuthenticator(context.Background(), cfg.OIDCIssuer, cfg.OIDCClientID)
		if err != nil {
			log.Error("OIDC discovery failed", "issuer", cfg.OIDCIssuer, "error", err)
			os.Exit(1)
		}
		authMiddleware = identity.NewMiddleware(authenticator, store)
	} else if cfg.AuthMode != "dev" {
		log.Error("unsupported authentication mode", "mode", cfg.AuthMode)
		os.Exit(1)
	}
	srv := &http.Server{Addr: cfg.Address, Handler: httpserver.New(cfg, log, db, store, authMiddleware).Handler(), ReadHeaderTimeout: 5 * time.Second}

	go func() {
		log.Info("api server listening", "address", cfg.Address)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("api server failed", "error", err)
			os.Exit(1)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
