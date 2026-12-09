package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/process"
	"github.com/kubepilot/kubepilot/internal/providers"
	"github.com/kubepilot/kubepilot/internal/provisioning"
	"github.com/kubepilot/kubepilot/internal/secrets"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := config.LoadProvisioner()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("configure Provisioner database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		log.Error("connect Provisioner database", "error", err)
		os.Exit(1)
	}
	resolver, err := loadSecretResolver(cfg)
	if err != nil {
		log.Error("configure Provisioner Secret backends", "error", err)
		os.Exit(1)
	}
	store := &platform.Store{DB: db}
	sshRunner := &providers.RealSSHRunner{Resolver: providers.SecretCredentialResolver{Resolver: resolver}, HostKeys: store, Timeout: cfg.SSHTimeout, MaxOutputBytes: cfg.MaxOutputBytes}
	sshExecutor := provisioning.SSHExecutor{Store: store, Runner: sshRunner}
	bootstrapInstaller := provisioning.SSHAgentBootstrapInstaller{Store: store, Executor: sshExecutor}
	handoff := provisioning.RegistrationTokenHandoff{Store: store, Installer: bootstrapInstaller}
	clusterProvisioner, err := provisioning.NewClusterProvisioner(store, sshExecutor, cfg.WorkerID, handoff)
	if err != nil {
		log.Error("configure Cluster Provisioner", "error", err)
		os.Exit(1)
	}
	clusterProvisioner.LeaseTTL = cfg.LeaseTTL
	clusterProvisioner.Environment = provisioningArtifactEnvironment(cfg)
	worker := provisioning.Worker{Queue: store, Processor: provisioning.ClusterTaskProcessor{Provisioner: clusterProvisioner}, Log: log, PollInterval: cfg.PollInterval, ErrorBackoff: cfg.ErrorBackoff}
	workerDone := make(chan error, 1)
	go func() { workerDone <- worker.Run(ctx) }()
	go func() {
		if err := <-workerDone; err != nil && !errors.Is(err, context.Canceled) {
			log.Error("Provisioner worker stopped", "error", err)
			stop()
		}
	}()
	log.Info("Provisioner runtime started", "worker_id", cfg.WorkerID, "poll_interval", cfg.PollInterval.String())
	if err := process.ServeContext(ctx, "provisioner", cfg.Address); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("Provisioner health server failed", "error", err)
		os.Exit(1)
	}
}

func provisioningArtifactEnvironment(cfg config.Provisioner) map[string]string {
	configured := map[string]string{
		"KUPILOT_RKE2_ARTIFACT_PATH":   cfg.RKE2ArtifactPath,
		"KUPILOT_RKE2_ARTIFACT_SHA256": cfg.RKE2ArtifactSHA256,
		"KUPILOT_K3S_ARTIFACT_PATH":    cfg.K3sArtifactPath,
		"KUPILOT_K3S_ARTIFACT_SHA256":  cfg.K3sArtifactSHA256,
	}
	environment := make(map[string]string, len(configured))
	for key, value := range configured {
		if value != "" {
			environment[key] = value
		}
	}
	return environment
}

func loadSecretResolver(cfg config.Provisioner) (secrets.Resolver, error) {
	var resolver secrets.Resolver
	var kubernetesError error
	var kubeConfig *rest.Config
	if cfg.Kubeconfig != "" {
		kubeConfig, kubernetesError = clientcmd.BuildConfigFromFlags("", cfg.Kubeconfig)
	} else {
		kubeConfig, kubernetesError = rest.InClusterConfig()
	}
	if kubernetesError == nil {
		client, err := kubernetes.NewForConfig(kubeConfig)
		if err != nil {
			return secrets.Resolver{}, fmt.Errorf("create Kubernetes Secret client: %w", err)
		}
		resolver.Kubernetes = secrets.KubernetesBackend{Client: client}
	}
	if cfg.VaultAddress != "" || cfg.VaultToken != "" {
		if cfg.VaultAddress == "" || cfg.VaultToken == "" {
			return secrets.Resolver{}, fmt.Errorf("VAULT_ADDR and VAULT_TOKEN must be configured together")
		}
		resolver.Vault = secrets.VaultKV2Backend{BaseURL: cfg.VaultAddress, Token: cfg.VaultToken}
	}
	if resolver.Kubernetes == nil && resolver.Vault == nil {
		return secrets.Resolver{}, fmt.Errorf("no Secret backend available: Kubernetes configuration failed: %w", kubernetesError)
	}
	return resolver, nil
}
