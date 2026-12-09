package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/agentcommands"
	"github.com/kubepilot/kubepilot/internal/agentidentity"
	"github.com/kubepilot/kubepilot/internal/agentresources"
	"github.com/kubepilot/kubepilot/internal/tlsconfig"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type resourceSnapshotProvider interface {
	FullSnapshot() (*agentv1.ResourceBatch, error)
	NextDeltaBatch(context.Context) (*agentv1.ResourceBatch, error)
}

func main() {
	address := flag.String("hub", "127.0.0.1:18443", "agent hub address")
	serverName := flag.String("server-name", "localhost", "TLS server name expected in the Agent Hub certificate")
	clusterID := flag.String("cluster-id", "cluster-dev", "managed cluster ID")
	agentID := flag.String("agent-id", "agent-dev", "stable Agent ID")
	ca := flag.String("ca", ".dev/certs/ca.crt", "CA certificate")
	cert := flag.String("cert", ".dev/certs/agent.crt", "agent certificate")
	key := flag.String("key", ".dev/certs/agent.key", "agent key")
	rotateBefore := flag.Duration("rotate-before", 6*time.Hour, "rotate the Agent certificate before expiry; zero disables rotation")
	commandLedgerPath := flag.String("command-ledger", "", "durable command receipt ledger; defaults beside the Agent key")
	receiptDelay := flag.Duration("receipt-delay", 0, "delay a newly executed command receipt; intended for recovery testing")
	resourceSync := flag.Bool("resource-sync", false, "enable Kubernetes resource synchronization")
	kubeconfig := flag.String("kubeconfig", "", "Kubernetes kubeconfig path; empty uses in-cluster configuration")
	resourceSyncTimeout := flag.Duration("resource-sync-timeout", 45*time.Second, "maximum time to synchronize the initial Kubernetes informer cache")
	once := flag.Bool("once", false, "send one heartbeat and exit")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	baseIdentity := agentidentity.Paths{Certificate: *cert, Key: *key, CA: *ca}
	if *commandLedgerPath == "" {
		*commandLedgerPath = *key + ".commands.json"
	}
	commandLedger, err := agentcommands.Open(*commandLedgerPath)
	if err != nil {
		log.Error("open Agent command ledger", "error", err)
		os.Exit(1)
	}
	identityPaths, err := agentidentity.Resolve(baseIdentity)
	if err != nil {
		log.Error("resolve Agent identity", "error", err)
		os.Exit(1)
	}
	tlsCfg, err := tlsconfig.Client(identityPaths.CA, identityPaths.Certificate, identityPaths.Key, *serverName)
	if err != nil {
		log.Error("load TLS", "error", err)
		os.Exit(1)
	}
	conn, err := grpc.NewClient(*address, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)))
	if err != nil {
		log.Error("connect", "error", err)
		os.Exit(1)
	}
	rotationContext, cancelRotation := context.WithTimeout(context.Background(), 30*time.Second)
	rotatedPaths, rotated, err := agentidentity.RotateIfNeeded(rotationContext, agentv1.NewAgentHubServiceClient(conn), baseIdentity, *rotateBefore)
	cancelRotation()
	if err != nil {
		log.Error("rotate Agent certificate", "error", err)
		os.Exit(1)
	}
	if rotated {
		_ = conn.Close()
		identityPaths = rotatedPaths
		log.Info("Agent certificate rotated", "certificate", rotatedPaths.Certificate)
	} else {
		_ = conn.Close()
	}
	var resourceProvider resourceSnapshotProvider
	if *resourceSync {
		config, configErr := kubernetesConfig(*kubeconfig)
		if configErr != nil {
			log.Error("load Kubernetes configuration", "error", configErr)
			os.Exit(1)
		}
		client, clientErr := kubernetes.NewForConfig(config)
		if clientErr != nil {
			log.Error("create Kubernetes client", "error", clientErr)
			os.Exit(1)
		}
		dynamicClient, dynamicErr := dynamic.NewForConfig(config)
		if dynamicErr != nil {
			log.Error("create Kubernetes dynamic client", "error", dynamicErr)
			os.Exit(1)
		}
		collector := agentresources.New(client)
		if syncErr := collector.Start(context.Background(), *resourceSyncTimeout); syncErr != nil {
			log.Error("synchronize Kubernetes resource cache", "error", syncErr)
			os.Exit(1)
		}
		resourceProvider = collector
		commandLedger.SetReleaseApplier(agentcommands.KubernetesReleaseApplier{Client: client})
		commandLedger.SetReleaseLogReader(agentcommands.KubernetesReleaseLogReader{Client: client})
		commandLedger.SetExposureApplier(agentcommands.KubernetesExposureApplier{Client: client, Dynamic: dynamicClient})
		commandLedger.SetVolumeApplier(agentcommands.KubernetesVolumeApplier{Client: client})
		commandLedger.SetVolumeExpander(agentcommands.KubernetesVolumeApplier{Client: client})
		commandLedger.SetVolumeDeleter(agentcommands.KubernetesVolumeApplier{Client: client})
		commandLedger.SetExistingVolumeBinder(agentcommands.KubernetesVolumeApplier{Client: client})
		log.Info("Kubernetes resource cache synchronized")
	}
	if err = runAgent(context.Background(), log, *address, *serverName, *clusterID, *agentID, identityPaths, commandLedger, resourceProvider, *receiptDelay, *once); err != nil {
		log.Error("Agent stopped", "error", err)
		os.Exit(1)
	}
}

func runAgent(ctx context.Context, log *slog.Logger, address, serverName, clusterID, agentID string, identityPaths agentidentity.Paths, commandLedger *agentcommands.Ledger, resourceProvider resourceSnapshotProvider, receiptDelay time.Duration, once bool) error {
	backoff := time.Second
	for {
		err := connectAndHeartbeat(ctx, log, address, serverName, clusterID, agentID, identityPaths, commandLedger, resourceProvider, receiptDelay, once)
		if err == nil || once || status.Code(err) == codes.Unauthenticated || status.Code(err) == codes.PermissionDenied {
			return err
		}
		log.Warn("Agent connection interrupted; reconnecting", "backoff", backoff.String(), "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func connectAndHeartbeat(ctx context.Context, log *slog.Logger, address, serverName, clusterID, agentID string, identityPaths agentidentity.Paths, commandLedger *agentcommands.Ledger, resourceProvider resourceSnapshotProvider, receiptDelay time.Duration, once bool) error {
	tlsCfg, err := tlsconfig.Client(identityPaths.CA, identityPaths.Certificate, identityPaths.Key, serverName)
	if err != nil {
		return fmt.Errorf("load TLS identity: %w", err)
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)))
	if err != nil {
		return err
	}
	defer conn.Close()
	stream, err := agentv1.NewAgentHubServiceClient(conn).Connect(ctx)
	if err != nil {
		return err
	}
	hello := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: 0, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_Hello{Hello: &agentv1.Hello{ProtocolVersion: "v1", AgentVersion: "dev"}}}
	if err := stream.Send(hello); err != nil {
		return err
	}
	welcome, err := stream.Recv()
	if err != nil {
		return err
	}
	sequence := welcome.GetAcknowledgedSequence()
	log.Info("Agent connection established", "acknowledged_sequence", sequence)
	if resourceProvider != nil {
		batch, snapshotErr := resourceProvider.FullSnapshot()
		if snapshotErr != nil {
			return fmt.Errorf("build Kubernetes resource snapshot: %w", snapshotErr)
		}
		sequence++
		message := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: sequence, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_ResourceBatch{ResourceBatch: batch}}
		if err := stream.Send(message); err != nil {
			return err
		}
		ack, err := stream.Recv()
		if err != nil {
			return err
		}
		if resync := ack.GetResync(); resync != nil {
			return status.Errorf(codes.Aborted, "Hub rejected initial resource snapshot after sequence %d: %s", resync.GetAfterSequence(), resync.GetReason())
		}
		if protocolError := ack.GetError(); protocolError != nil {
			return status.Errorf(codes.InvalidArgument, "Hub rejected resource snapshot: %s", protocolError.GetCode())
		}
		sequence = ack.GetAcknowledgedSequence()
		log.Info("Kubernetes resource snapshot acknowledged", "snapshot_id", batch.GetSnapshotId(), "resources", len(batch.GetResources()), "sequence", sequence)
	}
	forceFullResync := false
	for {
		if forceFullResync && resourceProvider != nil {
			batch, snapshotErr := resourceProvider.FullSnapshot()
			if snapshotErr != nil {
				return fmt.Errorf("build Kubernetes resource resync snapshot: %w", snapshotErr)
			}
			sequence++
			message := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: sequence, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_ResourceBatch{ResourceBatch: batch}}
			if err := stream.Send(message); err != nil {
				return err
			}
			ack, err := stream.Recv()
			if err != nil {
				return err
			}
			if resync := ack.GetResync(); resync != nil {
				sequence = resync.GetAfterSequence()
				continue
			}
			if protocolError := ack.GetError(); protocolError != nil {
				return status.Errorf(codes.InvalidArgument, "Hub rejected Kubernetes resource resync: %s", protocolError.GetCode())
			}
			sequence = ack.GetAcknowledgedSequence()
			forceFullResync = false
			log.Info("Kubernetes resource resync snapshot acknowledged", "snapshot_id", batch.GetSnapshotId(), "resources", len(batch.GetResources()), "sequence", sequence)
			continue
		}
		if resourceProvider != nil {
			batch, batchErr := resourceProvider.NextDeltaBatch(ctx)
			if batchErr != nil {
				return batchErr
			}
			if batch != nil && len(batch.GetResources()) > 0 {
				sequence++
				message := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: sequence, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_ResourceBatch{ResourceBatch: batch}}
				if err := stream.Send(message); err != nil {
					return err
				}
				ack, err := stream.Recv()
				if err != nil {
					return err
				}
				if resync := ack.GetResync(); resync != nil {
					return status.Errorf(codes.Aborted, "Hub requested full resource resync after sequence %d: %s", resync.GetAfterSequence(), resync.GetReason())
				}
				if protocolError := ack.GetError(); protocolError != nil {
					return status.Errorf(codes.InvalidArgument, "Hub rejected resource delta: %s", protocolError.GetCode())
				}
				sequence = ack.GetAcknowledgedSequence()
				log.Info("Kubernetes resource delta acknowledged", "snapshot_id", batch.GetSnapshotId(), "resources", len(batch.GetResources()), "sequence", sequence)
				continue
			}
		}
		sequence++
		heartbeat := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: sequence, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_Heartbeat{Heartbeat: &agentv1.Heartbeat{AgentVersion: "dev", KubernetesVersion: "kind", UptimeSeconds: sequence * 5}}}
		if err := stream.Send(heartbeat); err != nil {
			return err
		}
		ack, err := stream.Recv()
		if err != nil {
			return err
		}
		if resync := ack.GetResync(); resync != nil {
			sequence = resync.GetAfterSequence()
			forceFullResync = resourceProvider != nil
			log.Warn("Hub requested Agent resync", "reason", resync.GetReason(), "after_sequence", sequence)
			continue
		}
		sequence = ack.GetAcknowledgedSequence()
		log.Info("heartbeat acknowledged", "sequence", ack.GetAcknowledgedSequence())
		if command := ack.GetCommand(); command != nil {
			receipt, replayed, executeErr := commandLedger.Execute(command)
			if executeErr != nil {
				return executeErr
			}
			log.Info("Agent command prepared", "command_id", receipt.CommandID, "status", receipt.Status, "replayed", replayed)
			if !replayed && receiptDelay > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(receiptDelay):
				}
			}
			sequence++
			commandReceipt := &agentv1.CommandReceipt{CommandId: receipt.CommandID, Status: receipt.Status, ResultJson: receipt.Result}
			if receipt.ErrorCode != "" {
				commandReceipt.Error = &agentv1.ProtocolError{Code: receipt.ErrorCode, Message: receipt.ErrorText}
			}
			message := &agentv1.ConnectRequest{MessageId: fmt.Sprintf("agent-%d", time.Now().UnixNano()), ClusterId: clusterID, AgentId: agentID, Sequence: sequence, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_CommandReceipt{CommandReceipt: commandReceipt}}
			if err := stream.Send(message); err != nil {
				return err
			}
			receiptAck, err := stream.Recv()
			if err != nil {
				return err
			}
			if resync := receiptAck.GetResync(); resync != nil {
				sequence = resync.GetAfterSequence()
				forceFullResync = resourceProvider != nil
				continue
			}
			sequence = receiptAck.GetAcknowledgedSequence()
			log.Info("Agent command receipt acknowledged", "command_id", receipt.CommandID, "status", receipt.Status, "replayed", replayed)
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func kubernetesConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	return rest.InClusterConfig()
}
