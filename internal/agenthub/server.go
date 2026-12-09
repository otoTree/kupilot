package agenthub

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/platform"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type HubStore interface {
	ValidateAgentCertificate(context.Context, string, string, string) error
	RotateAgentCertificate(context.Context, string, string, string, string, []byte) (platform.AgentCertificate, error)
	OpenAgentConnection(context.Context, platform.AgentConnectionOpen) (int64, error)
	RecordAgentMessage(context.Context, platform.AgentInboundMessage) (platform.AgentMessageDisposition, error)
	RecordAgentResourceBatch(context.Context, platform.AgentResourceBatchInput) (platform.AgentMessageDisposition, error)
	CloseAgentConnection(context.Context, string, string, string) error
	ClaimAgentCommand(context.Context, string, string) (platform.AgentCommand, bool, error)
	RecordAgentCommandReceipt(context.Context, platform.AgentCommandReceiptInput) (platform.AgentMessageDisposition, platform.AgentCommand, error)
}

type AgentIdentity struct {
	SerialHex string
	ClusterID string
	AgentID   string
}

type Server struct {
	agentv1.UnimplementedAgentHubServiceServer
	log       *slog.Logger
	store     HubStore
	mu        sync.Mutex
	seen      map[string]struct{}
	sequences map[string]int64
}

func New(log *slog.Logger, stores ...HubStore) *Server {
	var store HubStore
	if len(stores) > 0 {
		store = stores[0]
	}
	return &Server{log: log, store: store, seen: map[string]struct{}{}, sequences: map[string]int64{}}
}

func (s *Server) Connect(stream agentv1.AgentHubService_ConnectServer) error {
	identity, err := s.peerIdentity(stream.Context(), true)
	if err != nil {
		return err
	}
	connectionID := uuid.NewString()
	opened := false
	defer func() {
		if opened && identity != nil && s.store != nil {
			if closeErr := s.store.CloseAgentConnection(context.Background(), identity.ClusterID, identity.AgentID, connectionID); closeErr != nil {
				s.log.Error("close Agent connection state", "cluster_id", identity.ClusterID, "agent_id", identity.AgentID, "error", closeErr)
			}
		}
	}()
	for {
		message, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if identity != nil {
			if err := s.store.ValidateAgentCertificate(stream.Context(), identity.SerialHex, identity.ClusterID, identity.AgentID); err != nil {
				return status.Error(codes.Unauthenticated, "Agent certificate was revoked, expired, or superseded")
			}
			if message.GetClusterId() != identity.ClusterID || message.GetAgentId() != identity.AgentID {
				return status.Error(codes.PermissionDenied, "Agent identity does not match the mTLS certificate")
			}
		}
		s.log.Info("agent message", "cluster_id", message.GetClusterId(), "agent_id", message.GetAgentId(), "sequence", message.GetSequence())
		response := &agentv1.ConnectResponse{
			MessageId: fmt.Sprintf("hub-%d", time.Now().UnixNano()),
			SentAt:    timestamppb.Now(),
		}
		if hello := message.GetHello(); hello != nil {
			var lastSequence int64
			if s.store != nil {
				if identity == nil {
					return status.Error(codes.Unauthenticated, "mTLS identity is required for persistent Agent state")
				}
				lastSequence, err = s.store.OpenAgentConnection(stream.Context(), platform.AgentConnectionOpen{ClusterID: identity.ClusterID, AgentID: identity.AgentID, CertificateSerial: identity.SerialHex, ConnectionID: connectionID, MessageID: message.GetMessageId(), ProtocolVersion: hello.GetProtocolVersion(), AgentVersion: hello.GetAgentVersion(), SentAt: protobufTime(message.GetSentAt())})
				if err != nil {
					return agentStateError(err)
				}
			} else {
				s.mu.Lock()
				lastSequence = s.sequences[message.GetClusterId()+"/"+message.GetAgentId()]
				s.mu.Unlock()
			}
			opened = true
			response.AcknowledgedSequence = lastSequence
			response.Payload = &agentv1.ConnectResponse_Welcome{Welcome: &agentv1.Welcome{ProtocolVersion: "v1", HeartbeatIntervalSeconds: 5}}
			if err := stream.Send(response); err != nil {
				return err
			}
			continue
		}
		if !opened {
			return status.Error(codes.FailedPrecondition, "Hello must be the first Agent message")
		}
		kind := payloadKind(message)
		var disposition platform.AgentMessageDisposition
		inbound := platform.AgentInboundMessage{ClusterID: message.GetClusterId(), AgentID: message.GetAgentId(), ConnectionID: connectionID, MessageID: message.GetMessageId(), Sequence: message.GetSequence(), PayloadKind: kind, SentAt: protobufTime(message.GetSentAt()), AgentVersion: heartbeatAgentVersion(message), KubernetesVersion: heartbeatKubernetesVersion(message)}
		if s.store != nil {
			if receipt := message.GetCommandReceipt(); receipt != nil {
				var receiptError json.RawMessage
				if receipt.GetError() != nil {
					receiptError, _ = json.Marshal(map[string]string{"code": receipt.GetError().GetCode(), "message": receipt.GetError().GetMessage()})
				}
				disposition, _, err = s.store.RecordAgentCommandReceipt(stream.Context(), platform.AgentCommandReceiptInput{Message: inbound, CommandID: receipt.GetCommandId(), Status: receipt.GetStatus(), Result: receipt.GetResultJson(), Error: receiptError})
			} else if batch := message.GetResourceBatch(); batch != nil {
				resources := make([]platform.AgentResourceSummaryInput, 0, len(batch.GetResources()))
				for _, resource := range batch.GetResources() {
					resources = append(resources, platform.AgentResourceSummaryInput{APIVersion: resource.GetApiVersion(), Kind: resource.GetKind(), Namespace: resource.GetNamespace(), Name: resource.GetName(), UID: resource.GetUid(), ResourceVersion: resource.GetResourceVersion(), Summary: resource.GetSummaryJson(), Deleted: resource.GetDeleted()})
				}
				capabilities, marshalErr := json.Marshal(batch.GetCapabilities())
				if marshalErr != nil {
					return status.Error(codes.InvalidArgument, "invalid Agent capabilities")
				}
				disposition, err = s.store.RecordAgentResourceBatch(stream.Context(), platform.AgentResourceBatchInput{Message: inbound, FullSnapshot: batch.GetFullSnapshot(), SnapshotID: batch.GetSnapshotId(), Resources: resources, Capabilities: capabilities})
			} else {
				disposition, err = s.store.RecordAgentMessage(stream.Context(), inbound)
			}
			if err != nil {
				return agentStateError(err)
			}
		} else {
			disposition = s.recordInMemory(message)
		}
		response.AcknowledgedSequence = disposition.LastSequence
		if disposition.Duplicate {
			response.Payload = &agentv1.ConnectResponse_HeartbeatAck{HeartbeatAck: &agentv1.HeartbeatAck{Status: "duplicate"}}
		} else if disposition.Gap {
			response.Payload = &agentv1.ConnectResponse_Resync{Resync: &agentv1.ResyncRequest{Reason: "sequence_gap", AfterSequence: disposition.LastSequence}}
		} else {
			switch message.Payload.(type) {
			case *agentv1.ConnectRequest_Heartbeat:
				if s.store != nil {
					command, found, claimErr := s.store.ClaimAgentCommand(stream.Context(), message.GetClusterId(), message.GetAgentId())
					if claimErr != nil {
						return status.Error(codes.Internal, "claim Agent command")
					}
					if found {
						response.Payload = &agentv1.ConnectResponse_Command{Command: &agentv1.AgentCommand{CommandId: command.ID, Type: command.Type, Namespace: command.Namespace, PayloadJson: command.Payload, ResourceVersion: command.ExpectedResourceVersion, Deadline: timestamppb.New(command.Deadline)}}
					} else {
						response.Payload = &agentv1.ConnectResponse_HeartbeatAck{HeartbeatAck: &agentv1.HeartbeatAck{Status: "ok"}}
					}
				} else {
					response.Payload = &agentv1.ConnectResponse_HeartbeatAck{HeartbeatAck: &agentv1.HeartbeatAck{Status: "ok"}}
				}
			case *agentv1.ConnectRequest_ResourceBatch, *agentv1.ConnectRequest_CommandReceipt:
				response.Payload = &agentv1.ConnectResponse_HeartbeatAck{HeartbeatAck: &agentv1.HeartbeatAck{Status: "accepted"}}
			default:
				response.Payload = &agentv1.ConnectResponse_Error{Error: &agentv1.ProtocolError{Code: "UNKNOWN_PAYLOAD", Message: "unsupported payload"}}
			}
		}
		if err := stream.Send(response); err != nil {
			return err
		}
	}
}

func (s *Server) recordInMemory(message *agentv1.ConnectRequest) platform.AgentMessageDisposition {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := message.GetClusterId() + "/" + message.GetAgentId()
	last := s.sequences[key]
	if _, duplicate := s.seen[message.GetMessageId()]; duplicate || message.GetSequence() <= last {
		return platform.AgentMessageDisposition{LastSequence: last, Duplicate: true}
	}
	if message.GetSequence() > last+1 {
		return platform.AgentMessageDisposition{LastSequence: last, Gap: true}
	}
	s.seen[message.GetMessageId()] = struct{}{}
	s.sequences[key] = message.GetSequence()
	return platform.AgentMessageDisposition{LastSequence: message.GetSequence()}
}

func payloadKind(message *agentv1.ConnectRequest) string {
	switch message.Payload.(type) {
	case *agentv1.ConnectRequest_Heartbeat:
		return "heartbeat"
	case *agentv1.ConnectRequest_ResourceBatch:
		return "resource_batch"
	case *agentv1.ConnectRequest_CommandReceipt:
		return "command_receipt"
	default:
		return "unknown"
	}
}

func heartbeatAgentVersion(message *agentv1.ConnectRequest) string {
	if heartbeat := message.GetHeartbeat(); heartbeat != nil {
		return heartbeat.GetAgentVersion()
	}
	return ""
}

func heartbeatKubernetesVersion(message *agentv1.ConnectRequest) string {
	if heartbeat := message.GetHeartbeat(); heartbeat != nil {
		return heartbeat.GetKubernetesVersion()
	}
	return ""
}

func protobufTime(value *timestamppb.Timestamp) time.Time {
	if value == nil || !value.IsValid() {
		return time.Time{}
	}
	return value.AsTime()
}

func agentStateError(err error) error {
	if errors.Is(err, platform.ErrAgentMessageState) {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	return status.Error(codes.Internal, "persist Agent connection state")
}

func (s *Server) RotateCertificate(ctx context.Context, request *agentv1.RotateCertificateRequest) (*agentv1.RotateCertificateResponse, error) {
	if s.store == nil {
		return nil, status.Error(codes.FailedPrecondition, "Agent certificate rotation is not configured")
	}
	identity, err := s.peerIdentity(ctx, false)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		return nil, status.Error(codes.Unauthenticated, "mTLS client certificate is required")
	}
	if request == nil || strings.TrimSpace(request.GetRequestId()) == "" {
		return nil, status.Error(codes.InvalidArgument, "request_id is required")
	}
	item, err := s.store.RotateAgentCertificate(ctx, identity.SerialHex, identity.ClusterID, identity.AgentID, request.GetRequestId(), request.GetCsrPem())
	if err != nil {
		switch {
		case errors.Is(err, platform.ErrAgentCertificateIdentity):
			return nil, status.Error(codes.Unauthenticated, err.Error())
		case errors.Is(err, platform.ErrAgentCertificateRotation):
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		case errors.Is(err, platform.ErrInvalidInput):
			return nil, status.Error(codes.InvalidArgument, err.Error())
		default:
			return nil, status.Error(codes.Internal, "certificate rotation failed")
		}
	}
	return &agentv1.RotateCertificateResponse{CertificatePem: []byte(item.CertificatePEM), ClientCaCertificatePem: []byte(item.CACertificatePEM), SerialHex: item.SerialHex, FingerprintSha256: item.FingerprintSHA256, PublicKeyFingerprint: item.PublicKeyFingerprint, NotBefore: timestamppb.New(item.NotBefore), NotAfter: timestamppb.New(item.NotAfter)}, nil
}

func (s *Server) peerIdentity(ctx context.Context, requireActive bool) (*AgentIdentity, error) {
	if s.store == nil {
		return nil, nil
	}
	p, ok := peer.FromContext(ctx)
	if !ok || p.AuthInfo == nil {
		return nil, status.Error(codes.Unauthenticated, "mTLS client certificate is required")
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.PeerCertificates) == 0 || len(tlsInfo.State.VerifiedChains) == 0 {
		return nil, status.Error(codes.Unauthenticated, "verified mTLS client certificate is required")
	}
	identity, err := IdentityFromCertificate(tlsInfo.State.PeerCertificates[0])
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, err.Error())
	}
	if requireActive {
		if err := s.store.ValidateAgentCertificate(ctx, identity.SerialHex, identity.ClusterID, identity.AgentID); err != nil {
			return nil, status.Error(codes.Unauthenticated, "Agent certificate is revoked, expired, or unknown")
		}
	}
	return &identity, nil
}

func IdentityFromCertificate(certificate *x509.Certificate) (AgentIdentity, error) {
	if certificate == nil || len(certificate.URIs) != 1 || certificate.SerialNumber == nil {
		return AgentIdentity{}, fmt.Errorf("invalid Agent certificate identity")
	}
	u := certificate.URIs[0]
	if u.Scheme != "spiffe" || u.Host != "kubepilot" {
		return AgentIdentity{}, fmt.Errorf("invalid Agent certificate SPIFFE URI")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "cluster" || parts[2] != "agent" || parts[1] == "" || parts[3] == "" {
		return AgentIdentity{}, fmt.Errorf("invalid Agent certificate SPIFFE URI")
	}
	return AgentIdentity{SerialHex: strings.ToLower(certificate.SerialNumber.Text(16)), ClusterID: parts[1], AgentID: parts[3]}, nil
}
