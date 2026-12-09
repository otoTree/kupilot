package main

import (
	"context"
	"crypto/tls"
	"flag"
	"log/slog"
	"net"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/agenthub"
	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/tlsconfig"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	address := flag.String("address", "127.0.0.1:18443", "listen address")
	ca := flag.String("ca", ".dev/certs/ca.crt", "client CA")
	caKey := flag.String("agent-ca-key", ".dev/certs/ca.key", "client CA signing key")
	cert := flag.String("cert", ".dev/certs/hub.crt", "server certificate")
	key := flag.String("key", ".dev/certs/hub.key", "server key")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	insecure := os.Getenv("KUPILOT_AGENT_HUB_INSECURE") == "true"
	if err := config.ValidateAgentHubSecurity(config.RuntimeMode(), insecure); err != nil {
		log.Error("unsafe Agent Hub runtime configuration", "error", err)
		os.Exit(1)
	}
	lis, err := net.Listen("tcp", *address)
	if err != nil {
		log.Error("listen", "error", err)
		os.Exit(1)
	}
	var server *grpc.Server
	var hub *agenthub.Server
	if insecure {
		server = grpc.NewServer()
		hub = agenthub.New(log)
		log.Warn("agent hub is running without TLS; this mode is for local kind only")
	} else {
		tlsCfg, tlsErr := tlsconfig.Server(*ca, *cert, *key)
		if tlsErr != nil {
			log.Error("load TLS", "error", tlsErr)
			os.Exit(1)
		}
		server = grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg.Clone())))
		databaseURL := os.Getenv("DATABASE_URL")
		if databaseURL == "" {
			databaseURL = "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"
		}
		db, dbErr := pgxpool.New(context.Background(), databaseURL)
		if dbErr != nil {
			log.Error("configure Agent Hub database", "error", dbErr)
			os.Exit(1)
		}
		defer db.Close()
		caCertificatePEM, readErr := os.ReadFile(*ca)
		if readErr != nil {
			log.Error("read Agent CA certificate", "error", readErr)
			os.Exit(1)
		}
		caKeyPEM, readErr := os.ReadFile(*caKey)
		if readErr != nil {
			log.Error("read Agent CA signing key", "error", readErr)
			os.Exit(1)
		}
		authority, loadErr := pki.Load(caCertificatePEM, caKeyPEM)
		if loadErr != nil {
			log.Error("load Agent CA", "error", loadErr)
			os.Exit(1)
		}
		hub = agenthub.New(log, &platform.Store{DB: db, AgentCA: authority})
	}
	agentv1.RegisterAgentHubServiceServer(server, hub)
	log.Info("agent hub listening", "address", *address, "tls", tls.VersionTLS13)
	if err := server.Serve(lis); err != nil {
		log.Error("serve", "error", err)
		os.Exit(1)
	}
}
