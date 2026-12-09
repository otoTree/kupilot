package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const (
	maxAgentResourceBatchSize = 10000
	maxAgentSummarySize       = 64 * 1024
)

type AgentResourceSummaryInput struct {
	APIVersion      string
	Kind            string
	Namespace       string
	Name            string
	UID             string
	ResourceVersion string
	Summary         json.RawMessage
	Deleted         bool
}

type AgentResourceBatchInput struct {
	Message      AgentInboundMessage
	FullSnapshot bool
	SnapshotID   string
	Resources    []AgentResourceSummaryInput
	Capabilities json.RawMessage
}

func (s *Store) RecordAgentResourceBatch(ctx context.Context, input AgentResourceBatchInput) (AgentMessageDisposition, error) {
	input.SnapshotID = strings.TrimSpace(input.SnapshotID)
	if input.Message.PayloadKind != "resource_batch" || input.SnapshotID == "" || len(input.Resources) > maxAgentResourceBatchSize {
		return AgentMessageDisposition{}, ErrAgentMessageState
	}
	if len(input.Capabilities) == 0 {
		input.Capabilities = json.RawMessage(`[]`)
	}
	if !json.Valid(input.Capabilities) {
		return AgentMessageDisposition{}, ErrAgentMessageState
	}
	for index := range input.Resources {
		input.Resources[index].APIVersion = strings.TrimSpace(input.Resources[index].APIVersion)
		input.Resources[index].Kind = strings.TrimSpace(input.Resources[index].Kind)
		input.Resources[index].Namespace = strings.TrimSpace(input.Resources[index].Namespace)
		input.Resources[index].Name = strings.TrimSpace(input.Resources[index].Name)
		input.Resources[index].UID = strings.TrimSpace(input.Resources[index].UID)
		input.Resources[index].ResourceVersion = strings.TrimSpace(input.Resources[index].ResourceVersion)
		if err := validateAgentResource(input.Resources[index]); err != nil {
			return AgentMessageDisposition{}, err
		}
	}

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentMessageDisposition{}, err
	}
	defer tx.Rollback(ctx)
	lastSequence, disposition, err := lockAgentMessage(ctx, tx, input.Message)
	if err != nil || disposition.Duplicate || disposition.Gap {
		if err == nil {
			err = tx.Commit(ctx)
		}
		return disposition, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_inbound_messages(message_id,cluster_id,agent_id,connection_id,sequence,payload_kind,sent_at) VALUES($1,$2,$3,$4,$5,'resource_batch',$6)`, input.Message.MessageID, input.Message.ClusterID, input.Message.AgentID, input.Message.ConnectionID, input.Message.Sequence, nullableAgentTime(input.Message.SentAt)); err != nil {
		return AgentMessageDisposition{}, err
	}
	if input.FullSnapshot {
		if _, err = tx.Exec(ctx, `INSERT INTO agent_resource_snapshots(cluster_id,snapshot_id,agent_id,message_id,full_snapshot,resource_count,capabilities) VALUES($1,$2,$3,$4,true,$5,$6) ON CONFLICT(cluster_id,snapshot_id) DO UPDATE SET agent_id=EXCLUDED.agent_id,message_id=EXCLUDED.message_id,resource_count=EXCLUDED.resource_count,capabilities=EXCLUDED.capabilities,received_at=now()`, input.Message.ClusterID, input.SnapshotID, input.Message.AgentID, input.Message.MessageID, len(input.Resources), input.Capabilities); err != nil {
			return AgentMessageDisposition{}, err
		}
	}
	for _, resource := range input.Resources {
		if input.FullSnapshot && resource.Deleted {
			return AgentMessageDisposition{}, ErrAgentMessageState
		}
		if resource.Deleted && string(resource.Summary) != `{}` {
			return AgentMessageDisposition{}, ErrAgentMessageState
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cluster_resource_summaries(cluster_id,api_version,kind,namespace,name,uid,resource_version,summary,last_seen_at,snapshot_id,deleted) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now(),$9,$10) ON CONFLICT(cluster_id,api_version,kind,namespace,name) DO UPDATE SET uid=EXCLUDED.uid,resource_version=EXCLUDED.resource_version,summary=EXCLUDED.summary,last_seen_at=now(),snapshot_id=EXCLUDED.snapshot_id,deleted=EXCLUDED.deleted`, input.Message.ClusterID, resource.APIVersion, resource.Kind, resource.Namespace, resource.Name, resource.UID, resource.ResourceVersion, resource.Summary, input.SnapshotID, resource.Deleted); err != nil {
			return AgentMessageDisposition{}, err
		}
		if err = reconcileStorageClassResource(ctx, tx, input.Message.ClusterID, resource); err != nil {
			return AgentMessageDisposition{}, err
		}
	}
	if input.FullSnapshot {
		if _, err = tx.Exec(ctx, `DELETE FROM cluster_resource_summaries WHERE cluster_id=$1 AND snapshot_id<>$2`, input.Message.ClusterID, input.SnapshotID); err != nil {
			return AgentMessageDisposition{}, err
		}
		if err = reconcileMissingStorageClasses(ctx, tx, input.Message.ClusterID); err != nil {
			return AgentMessageDisposition{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE agent_registrations SET last_sequence=$1,capabilities=$2,connection_expires_at=now()+interval '15 seconds',updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$3 AND agent_id=$4 AND connection_id=$5`, input.Message.Sequence, input.Capabilities, input.Message.ClusterID, input.Message.AgentID, input.Message.ConnectionID); err != nil {
		return AgentMessageDisposition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return AgentMessageDisposition{}, err
	}
	return AgentMessageDisposition{LastSequence: lastSequence + 1}, nil
}

func lockAgentMessage(ctx context.Context, tx pgx.Tx, input AgentInboundMessage) (int64, AgentMessageDisposition, error) {
	input.MessageID = strings.TrimSpace(input.MessageID)
	if validateID(input.ClusterID) != nil || validateID(input.ConnectionID) != nil || strings.TrimSpace(input.AgentID) == "" || input.MessageID == "" || input.Sequence <= 0 {
		return 0, AgentMessageDisposition{}, ErrAgentMessageState
	}
	var lastSequence int64
	err := tx.QueryRow(ctx, `SELECT last_sequence FROM agent_registrations WHERE cluster_id=$1 AND agent_id=$2 AND connection_id=$3 AND status='connected' FOR UPDATE`, input.ClusterID, input.AgentID, input.ConnectionID).Scan(&lastSequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, AgentMessageDisposition{}, ErrAgentMessageState
	}
	if err != nil {
		return 0, AgentMessageDisposition{}, err
	}
	var existingClusterID, existingAgentID string
	err = tx.QueryRow(ctx, `SELECT cluster_id,agent_id FROM agent_inbound_messages WHERE message_id=$1`, input.MessageID).Scan(&existingClusterID, &existingAgentID)
	if err == nil {
		if existingClusterID != input.ClusterID || existingAgentID != input.AgentID {
			return 0, AgentMessageDisposition{}, ErrAgentMessageState
		}
		return lastSequence, AgentMessageDisposition{LastSequence: lastSequence, Duplicate: true}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, AgentMessageDisposition{}, err
	}
	if input.Sequence <= lastSequence {
		return lastSequence, AgentMessageDisposition{LastSequence: lastSequence, Duplicate: true}, nil
	}
	if input.Sequence > lastSequence+1 {
		return lastSequence, AgentMessageDisposition{LastSequence: lastSequence, Gap: true}, nil
	}
	return lastSequence, AgentMessageDisposition{}, nil
}

func validateAgentResource(resource AgentResourceSummaryInput) error {
	if resource.Name == "" || resource.UID == "" || resource.ResourceVersion == "" || len(resource.Name) > 253 || len(resource.Namespace) > 253 || len(resource.UID) > 256 || len(resource.ResourceVersion) > 256 || len(resource.Summary) == 0 || len(resource.Summary) > maxAgentSummarySize || !json.Valid(resource.Summary) {
		return ErrAgentMessageState
	}
	allowed := map[string]string{
		"Deployment":            "apps/v1",
		"StatefulSet":           "apps/v1",
		"Pod":                   "v1",
		"Service":               "v1",
		"PersistentVolumeClaim": "v1",
		"Event":                 "v1",
		"StorageClass":          "storage.k8s.io/v1",
	}
	if expected, ok := allowed[resource.Kind]; !ok || expected != resource.APIVersion || resource.Kind == "Secret" {
		return ErrAgentMessageState
	}
	decoder := json.NewDecoder(bytes.NewReader(resource.Summary))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return ErrAgentMessageState
	}
	if containsSensitiveAgentField(value) {
		return fmt.Errorf("%w: resource summary contains a forbidden sensitive field", ErrAgentMessageState)
	}
	return nil
}

func containsSensitiveAgentField(value any) bool {
	forbidden := map[string]struct{}{"data": {}, "stringdata": {}, "token": {}, "kubeconfig": {}, "password": {}, "privatekey": {}, "clientsecret": {}, "secretbytes": {}}
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			normalized := strings.Map(func(r rune) rune {
				if unicode.IsLetter(r) || unicode.IsDigit(r) {
					return unicode.ToLower(r)
				}
				return -1
			}, key)
			if _, blocked := forbidden[normalized]; blocked || containsSensitiveAgentField(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if containsSensitiveAgentField(child) {
				return true
			}
		}
	}
	return false
}
