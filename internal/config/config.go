package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type API struct {
	RuntimeMode              string
	Address                  string
	DatabaseURL              string
	RedisAddress             string
	RedisPassword            string
	NATSURL                  string
	S3Endpoint               string
	ReadyTimeout             time.Duration
	AuthMode                 string
	OIDCIssuer               string
	OIDCClientID             string
	CORSAllowedOrigin        string
	ExpectedMigrationVersion int64
	AgentCACertFile          string
	AgentCAKeyFile           string
	ManagedDomainSuffix      string
	AliDNSEndpoint           string
	AliDNSAccessKeyID        string
	AliDNSAccessKeySecret    string
	AliDNSZone               string
}

type Provisioner struct {
	Address            string
	DatabaseURL        string
	WorkerID           string
	Kubeconfig         string
	VaultAddress       string
	VaultToken         string
	RKE2ArtifactPath   string
	RKE2ArtifactSHA256 string
	K3sArtifactPath    string
	K3sArtifactSHA256  string
	PollInterval       time.Duration
	ErrorBackoff       time.Duration
	LeaseTTL           time.Duration
	SSHTimeout         time.Duration
	MaxOutputBytes     int
}

type Worker struct {
	Address      string
	DatabaseURL  string
	WorkerID     string
	PollInterval time.Duration
	ErrorBackoff time.Duration
	LeaseTTL     time.Duration
	CommandTTL   time.Duration
}

type Scheduler struct {
	RuntimeMode                                                          string
	Address, DatabaseURL, WorkerID, DNSMode, GatewayTarget               string
	AliDNSEndpoint, AliDNSAccessKeyID, AliDNSAccessKeySecret, AliDNSZone string
	PollInterval, ErrorBackoff, LeaseTTL                                 time.Duration
}

func LoadAPI() API {
	return API{
		RuntimeMode:              env("KUPILOT_RUNTIME_MODE", "development"),
		Address:                  env("KUPILOT_API_ADDRESS", "127.0.0.1:18080"),
		DatabaseURL:              env("DATABASE_URL", "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"),
		RedisAddress:             env("REDIS_ADDR", "127.0.0.1:16379"),
		RedisPassword:            env("REDIS_PASSWORD", "kupilot_dev_only"),
		NATSURL:                  env("NATS_URL", "nats://127.0.0.1:14222"),
		S3Endpoint:               env("S3_ENDPOINT", "http://127.0.0.1:19010/minio/health/live"),
		ReadyTimeout:             2 * time.Second,
		AuthMode:                 env("KUPILOT_AUTH_MODE", "dev"),
		OIDCIssuer:               env("OIDC_ISSUER", "http://127.0.0.1:18081/dex"),
		OIDCClientID:             env("OIDC_CLIENT_ID", "kupilot-web"),
		CORSAllowedOrigin:        env("KUPILOT_CORS_ALLOWED_ORIGIN", "http://127.0.0.1:15173"),
		ExpectedMigrationVersion: 35,
		AgentCACertFile:          env("AGENT_CA_CERT_FILE", ""),
		AgentCAKeyFile:           env("AGENT_CA_KEY_FILE", ""),
		ManagedDomainSuffix:      env("KUPILOT_MANAGED_DOMAIN_SUFFIX", "apps.kupilot.test"),
		AliDNSEndpoint:           env("ALIDNS_ENDPOINT", "https://alidns.aliyuncs.com/"),
		AliDNSAccessKeyID:        env("ALIDNS_ACCESS_KEY_ID", ""),
		AliDNSAccessKeySecret:    env("ALIDNS_ACCESS_KEY_SECRET", ""),
		AliDNSZone:               env("ALIDNS_ZONE", ""),
	}
}

func LoadProvisioner() Provisioner {
	hostname, _ := os.Hostname()
	workerID := hostname + "-" + strconv.Itoa(os.Getpid())
	return Provisioner{
		Address:            env("KUPILOT_PROVISIONER_ADDRESS", "127.0.0.1:18084"),
		DatabaseURL:        env("DATABASE_URL", "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"),
		WorkerID:           env("KUPILOT_PROVISIONER_WORKER_ID", workerID),
		Kubeconfig:         env("KUPILOT_KUBECONFIG", ""),
		VaultAddress:       env("VAULT_ADDR", ""),
		VaultToken:         env("VAULT_TOKEN", ""),
		RKE2ArtifactPath:   env("KUPILOT_RKE2_ARTIFACT_PATH", ""),
		RKE2ArtifactSHA256: env("KUPILOT_RKE2_ARTIFACT_SHA256", ""),
		K3sArtifactPath:    env("KUPILOT_K3S_ARTIFACT_PATH", ""),
		K3sArtifactSHA256:  env("KUPILOT_K3S_ARTIFACT_SHA256", ""),
		PollInterval:       durationEnv("KUPILOT_PROVISIONER_POLL_INTERVAL", time.Second),
		ErrorBackoff:       durationEnv("KUPILOT_PROVISIONER_ERROR_BACKOFF", 2*time.Second),
		LeaseTTL:           durationEnv("KUPILOT_PROVISIONER_LEASE_TTL", 30*time.Second),
		SSHTimeout:         durationEnv("KUPILOT_PROVISIONER_SSH_TIMEOUT", 30*time.Second),
		MaxOutputBytes:     intEnv("KUPILOT_PROVISIONER_MAX_OUTPUT_BYTES", 1<<20),
	}
}

func LoadWorker() Worker {
	hostname, _ := os.Hostname()
	workerID := hostname + "-" + strconv.Itoa(os.Getpid())
	return Worker{
		Address:      env("KUPILOT_WORKER_ADDRESS", "127.0.0.1:18082"),
		DatabaseURL:  env("DATABASE_URL", "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"),
		WorkerID:     env("KUPILOT_WORKER_ID", workerID),
		PollInterval: durationEnv("KUPILOT_WORKER_POLL_INTERVAL", time.Second),
		ErrorBackoff: durationEnv("KUPILOT_WORKER_ERROR_BACKOFF", 2*time.Second),
		LeaseTTL:     durationEnv("KUPILOT_WORKER_LEASE_TTL", 30*time.Second),
		CommandTTL:   durationEnv("KUPILOT_WORKER_COMMAND_TTL", 10*time.Minute),
	}
}

func LoadScheduler() Scheduler {
	hostname, _ := os.Hostname()
	return Scheduler{
		RuntimeMode: env("KUPILOT_RUNTIME_MODE", "development"),
		Address:     env("KUPILOT_SCHEDULER_ADDRESS", "127.0.0.1:18083"), DatabaseURL: env("DATABASE_URL", "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"),
		WorkerID: env("KUPILOT_SCHEDULER_WORKER_ID", hostname+"-"+strconv.Itoa(os.Getpid())), DNSMode: env("KUPILOT_DNS_MODE", "disabled"), GatewayTarget: env("KUPILOT_GATEWAY_DNS_TARGET", ""),
		AliDNSEndpoint: env("ALIDNS_ENDPOINT", "https://alidns.aliyuncs.com/"), AliDNSAccessKeyID: env("ALIDNS_ACCESS_KEY_ID", ""), AliDNSAccessKeySecret: env("ALIDNS_ACCESS_KEY_SECRET", ""), AliDNSZone: env("ALIDNS_ZONE", ""),
		PollInterval: durationEnv("KUPILOT_SCHEDULER_POLL_INTERVAL", time.Second), ErrorBackoff: durationEnv("KUPILOT_SCHEDULER_ERROR_BACKOFF", 2*time.Second), LeaseTTL: durationEnv("KUPILOT_SCHEDULER_LEASE_TTL", 30*time.Second),
	}
}

func RuntimeMode() string { return env("KUPILOT_RUNTIME_MODE", "development") }

func ValidateAPISecurity(cfg API) error {
	if cfg.RuntimeMode != "development" && cfg.RuntimeMode != "production" {
		return fmt.Errorf("unsupported runtime mode %q", cfg.RuntimeMode)
	}
	if cfg.RuntimeMode == "production" && cfg.AuthMode != "oidc" {
		return fmt.Errorf("production API requires OIDC authentication")
	}
	return nil
}

func ValidateSchedulerSecurity(cfg Scheduler) error {
	if cfg.RuntimeMode != "development" && cfg.RuntimeMode != "production" {
		return fmt.Errorf("unsupported runtime mode %q", cfg.RuntimeMode)
	}
	if cfg.RuntimeMode == "production" && cfg.DNSMode == "fake" {
		return fmt.Errorf("production Scheduler rejects FakeDNS")
	}
	return nil
}

func ValidateAgentHubSecurity(runtimeMode string, insecure bool) error {
	if runtimeMode != "development" && runtimeMode != "production" {
		return fmt.Errorf("unsupported runtime mode %q", runtimeMode)
	}
	if runtimeMode == "production" && insecure {
		return fmt.Errorf("production Agent Hub requires mTLS")
	}
	return nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func intEnv(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}
