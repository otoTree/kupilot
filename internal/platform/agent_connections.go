package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

var ErrAgentMessageState = errors.New("invalid Agent connection or message state")

type AgentConnectionOpen struct {
	ClusterID         string
	AgentID           string
	CertificateSerial string
	ConnectionID      string
	MessageID         string
	ProtocolVersion   string
	AgentVersion      string
	SentAt            time.Time
}

type AgentInboundMessage struct {
	ClusterID         string
	AgentID           string
	ConnectionID      string
	MessageID         string
	Sequence          int64
	PayloadKind       string
	SentAt            time.Time
	AgentVersion      string
	KubernetesVersion string
}

type AgentMessageDisposition struct {
	LastSequence int64
	Duplicate    bool
	Gap          bool
}

type AgentConnection struct {
	ID                  string     `json:"id"`
	ClusterID           string     `json:"cluster_id"`
	AgentID             string     `json:"agent_id"`
	ProtocolVersion     string     `json:"protocol_version"`
	CertificateSerial   string     `json:"certificate_serial"`
	Status              string     `json:"status"`
	LastSequence        int64      `json:"last_sequence"`
	LastHeartbeatAt     *time.Time `json:"last_heartbeat_at,omitempty"`
	ConnectedAt         *time.Time `json:"connected_at,omitempty"`
	DisconnectedAt      *time.Time `json:"disconnected_at,omitempty"`
	ConnectionExpiresAt *time.Time `json:"connection_expires_at,omitempty"`
	AgentVersion        string     `json:"agent_version"`
	KubernetesVersion   string     `json:"kubernetes_version"`
	ResourceVersion     int64      `json:"resource_version"`
}

func (s *Store) OpenAgentConnection(ctx context.Context, input AgentConnectionOpen) (int64, error) {
	input.AgentID = strings.TrimSpace(input.AgentID)
	input.MessageID = strings.TrimSpace(input.MessageID)
	input.CertificateSerial = strings.ToLower(strings.TrimSpace(input.CertificateSerial))
	if validateID(input.ClusterID) != nil || validateID(input.ConnectionID) != nil || input.AgentID == "" || input.MessageID == "" || input.CertificateSerial == "" || input.ProtocolVersion == "" {
		return 0, ErrAgentMessageState
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	registrationID := uuid.NewString()
	var lastSequence int64
	err = tx.QueryRow(ctx, `INSERT INTO agent_registrations(id,cluster_id,agent_id,protocol_version,certificate_serial,status,last_sequence,connection_id,connected_at,disconnected_at,connection_expires_at,agent_version) VALUES($1,$2,$3,$4,$5,'connected',0,$6,now(),NULL,now()+interval '15 seconds',$7) ON CONFLICT(cluster_id) DO UPDATE SET protocol_version=EXCLUDED.protocol_version,certificate_serial=EXCLUDED.certificate_serial,status='connected',connection_id=EXCLUDED.connection_id,connected_at=now(),disconnected_at=NULL,connection_expires_at=now()+interval '15 seconds',agent_version=EXCLUDED.agent_version,updated_at=now(),resource_version=agent_registrations.resource_version+1 WHERE agent_registrations.agent_id=EXCLUDED.agent_id RETURNING last_sequence`, registrationID, input.ClusterID, input.AgentID, input.ProtocolVersion, input.CertificateSerial, input.ConnectionID, input.AgentVersion).Scan(&lastSequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrAgentMessageState
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_inbound_messages(message_id,cluster_id,agent_id,connection_id,sequence,payload_kind,sent_at) VALUES($1,$2,$3,$4,0,'hello',$5) ON CONFLICT(message_id) DO NOTHING`, input.MessageID, input.ClusterID, input.AgentID, input.ConnectionID, nullableAgentTime(input.SentAt)); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE clusters SET agent_id=$1,status='ready',updated_at=now(),resource_version=resource_version+1 WHERE id=$2 AND (agent_id IS NULL OR agent_id=$1)`, input.AgentID, input.ClusterID); err != nil {
		return 0, err
	}
	return lastSequence, tx.Commit(ctx)
}

func (s *Store) RecordAgentMessage(ctx context.Context, input AgentInboundMessage) (AgentMessageDisposition, error) {
	input.MessageID = strings.TrimSpace(input.MessageID)
	input.PayloadKind = strings.TrimSpace(input.PayloadKind)
	if validateID(input.ClusterID) != nil || validateID(input.ConnectionID) != nil || input.AgentID == "" || input.MessageID == "" || input.Sequence <= 0 || input.PayloadKind == "" {
		return AgentMessageDisposition{}, ErrAgentMessageState
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentMessageDisposition{}, err
	}
	defer tx.Rollback(ctx)
	var lastSequence int64
	err = tx.QueryRow(ctx, `SELECT last_sequence FROM agent_registrations WHERE cluster_id=$1 AND agent_id=$2 AND connection_id=$3 AND status='connected' FOR UPDATE`, input.ClusterID, input.AgentID, input.ConnectionID).Scan(&lastSequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentMessageDisposition{}, ErrAgentMessageState
	}
	if err != nil {
		return AgentMessageDisposition{}, err
	}
	var existingClusterID, existingAgentID string
	err = tx.QueryRow(ctx, `SELECT cluster_id,agent_id FROM agent_inbound_messages WHERE message_id=$1`, input.MessageID).Scan(&existingClusterID, &existingAgentID)
	if err == nil {
		if existingClusterID != input.ClusterID || existingAgentID != input.AgentID {
			return AgentMessageDisposition{}, ErrAgentMessageState
		}
		return AgentMessageDisposition{LastSequence: lastSequence, Duplicate: true}, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return AgentMessageDisposition{}, err
	}
	if input.Sequence <= lastSequence {
		return AgentMessageDisposition{LastSequence: lastSequence, Duplicate: true}, tx.Commit(ctx)
	}
	if input.Sequence > lastSequence+1 {
		return AgentMessageDisposition{LastSequence: lastSequence, Gap: true}, tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_inbound_messages(message_id,cluster_id,agent_id,connection_id,sequence,payload_kind,sent_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, input.MessageID, input.ClusterID, input.AgentID, input.ConnectionID, input.Sequence, input.PayloadKind, nullableAgentTime(input.SentAt)); err != nil {
		return AgentMessageDisposition{}, err
	}
	if input.PayloadKind == "heartbeat" {
		_, err = tx.Exec(ctx, `UPDATE agent_registrations SET last_sequence=$1,last_heartbeat_at=now(),connection_expires_at=now()+interval '15 seconds',agent_version=$2,kubernetes_version=$3,updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$4 AND agent_id=$5 AND connection_id=$6`, input.Sequence, input.AgentVersion, input.KubernetesVersion, input.ClusterID, input.AgentID, input.ConnectionID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE agent_registrations SET last_sequence=$1,connection_expires_at=now()+interval '15 seconds',updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$2 AND agent_id=$3 AND connection_id=$4`, input.Sequence, input.ClusterID, input.AgentID, input.ConnectionID)
	}
	if err != nil {
		return AgentMessageDisposition{}, err
	}
	return AgentMessageDisposition{LastSequence: input.Sequence}, tx.Commit(ctx)
}

func (s *Store) CloseAgentConnection(ctx context.Context, clusterID, agentID, connectionID string) error {
	if validateID(clusterID) != nil || validateID(connectionID) != nil || strings.TrimSpace(agentID) == "" {
		return ErrAgentMessageState
	}
	_, err := s.DB.Exec(ctx, `UPDATE agent_registrations SET status='disconnected',disconnected_at=now(),connection_expires_at=NULL,updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$1 AND agent_id=$2 AND connection_id=$3`, clusterID, agentID, connectionID)
	return err
}

func (s *Store) ListAgentConnections(ctx context.Context, principal identity.Principal, clusterID string) ([]AgentConnection, error) {
	if validateID(clusterID) != nil {
		return nil, ErrInvalidInput
	}
	if err := s.requireAllowed(ctx, principal, "agent_connection", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,cluster_id,agent_id,protocol_version,certificate_serial,CASE WHEN status='connected' AND connection_expires_at<now() THEN 'stale' ELSE status END,last_sequence,last_heartbeat_at,connected_at,disconnected_at,connection_expires_at,agent_version,kubernetes_version,resource_version FROM agent_registrations WHERE cluster_id=$1 ORDER BY created_at`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentConnection{}
	for rows.Next() {
		var item AgentConnection
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.AgentID, &item.ProtocolVersion, &item.CertificateSerial, &item.Status, &item.LastSequence, &item.LastHeartbeatAt, &item.ConnectedAt, &item.DisconnectedAt, &item.ConnectionExpiresAt, &item.AgentVersion, &item.KubernetesVersion, &item.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func nullableAgentTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}

func (d AgentMessageDisposition) String() string {
	return fmt.Sprintf("last=%d duplicate=%t gap=%t", d.LastSequence, d.Duplicate, d.Gap)
}
