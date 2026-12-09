package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type AgentCommand struct {
	ID                      string          `json:"id"`
	ClusterID               string          `json:"cluster_id"`
	AgentID                 string          `json:"agent_id"`
	OperationID             string          `json:"operation_id"`
	Type                    string          `json:"type"`
	Namespace               string          `json:"namespace"`
	Payload                 json.RawMessage `json:"payload"`
	ExpectedResourceVersion int64           `json:"expected_resource_version"`
	Status                  string          `json:"status"`
	DeliveryAttempts        int             `json:"delivery_attempts"`
	LeaseUntil              *time.Time      `json:"lease_until,omitempty"`
	Deadline                time.Time       `json:"deadline"`
	CompletedAt             *time.Time      `json:"completed_at,omitempty"`
	Result                  json.RawMessage `json:"result,omitempty"`
	Error                   json.RawMessage `json:"error,omitempty"`
	ResourceVersion         int64           `json:"resource_version"`
	CreatedAt               time.Time       `json:"created_at"`
	UpdatedAt               time.Time       `json:"updated_at"`
}

type AgentCommandSubmission struct {
	Command   AgentCommand `json:"command"`
	Operation Operation    `json:"operation"`
}

type AgentCommandReceiptInput struct {
	Message   AgentInboundMessage
	CommandID string
	Status    string
	Result    json.RawMessage
	Error     json.RawMessage
}

func (s *Store) CreateAgentCommand(ctx context.Context, principal identity.Principal, clusterID, agentID, commandType, namespace string, payload json.RawMessage, expectedResourceVersion int64, ttl time.Duration, cmd Command) (AgentCommandSubmission, error) {
	agentID = strings.TrimSpace(agentID)
	commandType = strings.TrimSpace(commandType)
	namespace = strings.TrimSpace(namespace)
	if validateID(clusterID) != nil || agentID == "" || !allowedAgentCommandType(commandType) || len(payload) > 64*1024 || !json.Valid(payload) || expectedResourceVersion < 0 || ttl < 10*time.Second || ttl > 24*time.Hour {
		return AgentCommandSubmission{}, fmt.Errorf("%w: invalid Agent command", ErrInvalidInput)
	}
	if namespace != "" {
		return AgentCommandSubmission{}, fmt.Errorf("%w: diagnostic commands cannot target a namespace", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, principal, "agent_command", "manage"); err != nil {
		return AgentCommandSubmission{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentCommandSubmission{}, err
	}
	defer tx.Rollback(ctx)
	idempotencyOperation := "agent_command.create:" + clusterID
	replay, err := claimIdempotency(ctx, tx, principal, idempotencyOperation, cmd)
	if err != nil {
		return AgentCommandSubmission{}, err
	}
	if replay != nil {
		var submission AgentCommandSubmission
		return submission, json.Unmarshal(replay, &submission)
	}
	var registered bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_registrations WHERE cluster_id=$1 AND agent_id=$2)`, clusterID, agentID).Scan(&registered); err != nil {
		return AgentCommandSubmission{}, err
	}
	if !registered {
		return AgentCommandSubmission{}, ErrNotFound
	}
	commandID, operationID := uuid.NewString(), uuid.NewString()
	deadline := time.Now().UTC().Add(ttl)
	var submission AgentCommandSubmission
	submission.Command = AgentCommand{ID: commandID, ClusterID: clusterID, AgentID: agentID, OperationID: operationID, Type: commandType, Namespace: namespace, Payload: payload, ExpectedResourceVersion: expectedResourceVersion, Status: "queued", Deadline: deadline, ResourceVersion: 1}
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash) VALUES($1,$2,$3,$4,'agent_command',$5,$6,'pending',0,$7,$8) RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`, operationID, principal.TenantID, principal.UserID, cmd.RequestID, commandID, "agent.command."+commandType, cmd.IdempotencyKey, cmd.RequestHash).Scan(&submission.Operation.ID, &submission.Operation.ResourceType, &submission.Operation.ResourceID, &submission.Operation.OperationType, &submission.Operation.Status, &submission.Operation.Progress, &submission.Operation.Result, &submission.Operation.Error, &submission.Operation.CreatedAt, &submission.Operation.UpdatedAt, &submission.Operation.IdempotencyKey)
	if err != nil {
		return AgentCommandSubmission{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,expected_resource_version,deadline) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING created_at,updated_at`, commandID, principal.TenantID, clusterID, agentID, operationID, principal.UserID, commandType, namespace, payload, expectedResourceVersion, deadline).Scan(&submission.Command.CreatedAt, &submission.Command.UpdatedAt)
	if err != nil {
		return AgentCommandSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'Agent command queued')`, operationID); err != nil {
		return AgentCommandSubmission{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "agent_command.create", "agent_command", commandID, cmd, map[string]any{"cluster_id": clusterID, "agent_id": agentID, "type": commandType, "operation_id": operationID}); err != nil {
		return AgentCommandSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, idempotencyOperation, cmd, 202, commandID, submission); err != nil {
		return AgentCommandSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}

func (s *Store) ListAgentCommands(ctx context.Context, principal identity.Principal, clusterID string) ([]AgentCommand, error) {
	if validateID(clusterID) != nil {
		return nil, ErrInvalidInput
	}
	if err := s.requireAllowed(ctx, principal, "agent_command", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,cluster_id,agent_id,operation_id,type,namespace,payload,expected_resource_version,status,delivery_attempts,lease_until,deadline,completed_at,result,error,resource_version,created_at,updated_at FROM agent_commands WHERE cluster_id=$1 ORDER BY created_at DESC LIMIT 100`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentCommand{}
	for rows.Next() {
		var item AgentCommand
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.AgentID, &item.OperationID, &item.Type, &item.Namespace, &item.Payload, &item.ExpectedResourceVersion, &item.Status, &item.DeliveryAttempts, &item.LeaseUntil, &item.Deadline, &item.CompletedAt, &item.Result, &item.Error, &item.ResourceVersion, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ClaimAgentCommand(ctx context.Context, clusterID, agentID string) (AgentCommand, bool, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentCommand{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `WITH expired AS (UPDATE agent_commands SET status='expired',completed_at=now(),updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$1 AND agent_id=$2 AND status IN ('queued','leased') AND deadline<=now() RETURNING operation_id) UPDATE operations SET status='failed',progress=100,error='{"code":"COMMAND_EXPIRED"}'::jsonb,updated_at=now() WHERE id IN (SELECT operation_id FROM expired)`, clusterID, agentID); err != nil {
		return AgentCommand{}, false, err
	}
	var item AgentCommand
	err = tx.QueryRow(ctx, `SELECT id,cluster_id,agent_id,operation_id,type,namespace,payload,expected_resource_version,status,delivery_attempts,lease_until,deadline,completed_at,result,error,resource_version,created_at,updated_at FROM agent_commands WHERE cluster_id=$1 AND agent_id=$2 AND deadline>now() AND (status='queued' OR (status='leased' AND lease_until<=now())) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`, clusterID, agentID).Scan(&item.ID, &item.ClusterID, &item.AgentID, &item.OperationID, &item.Type, &item.Namespace, &item.Payload, &item.ExpectedResourceVersion, &item.Status, &item.DeliveryAttempts, &item.LeaseUntil, &item.Deadline, &item.CompletedAt, &item.Result, &item.Error, &item.ResourceVersion, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentCommand{}, false, tx.Commit(ctx)
	}
	if err != nil {
		return AgentCommand{}, false, err
	}
	err = tx.QueryRow(ctx, `UPDATE agent_commands SET status='leased',delivery_attempts=delivery_attempts+1,lease_until=now()+interval '10 seconds',delivered_at=COALESCE(delivered_at,now()),updated_at=now(),resource_version=resource_version+1 WHERE id=$1 RETURNING status,delivery_attempts,lease_until,resource_version,updated_at`, item.ID).Scan(&item.Status, &item.DeliveryAttempts, &item.LeaseUntil, &item.ResourceVersion, &item.UpdatedAt)
	if err != nil {
		return AgentCommand{}, false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE operations SET status='running',progress=10,updated_at=now() WHERE id=$1 AND status='pending'`, item.OperationID); err != nil {
		return AgentCommand{}, false, err
	}
	return item, true, tx.Commit(ctx)
}

func (s *Store) RecordAgentCommandReceipt(ctx context.Context, input AgentCommandReceiptInput) (AgentMessageDisposition, AgentCommand, error) {
	if validateID(input.CommandID) != nil || (input.Status != "succeeded" && input.Status != "failed") || len(input.Result) > 512*1024 || len(input.Error) > 64*1024 || !jsonOrNullValid(input.Result) || !jsonOrNullValid(input.Error) {
		return AgentMessageDisposition{}, AgentCommand{}, ErrAgentMessageState
	}
	message := input.Message
	if validateID(message.ClusterID) != nil || validateID(message.ConnectionID) != nil || message.AgentID == "" || strings.TrimSpace(message.MessageID) == "" || message.Sequence <= 0 {
		return AgentMessageDisposition{}, AgentCommand{}, ErrAgentMessageState
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	defer tx.Rollback(ctx)
	var lastSequence int64
	err = tx.QueryRow(ctx, `SELECT last_sequence FROM agent_registrations WHERE cluster_id=$1 AND agent_id=$2 AND connection_id=$3 AND status='connected' FOR UPDATE`, message.ClusterID, message.AgentID, message.ConnectionID).Scan(&lastSequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentMessageDisposition{}, AgentCommand{}, ErrAgentMessageState
	}
	if err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	var existing bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_inbound_messages WHERE message_id=$1)`, message.MessageID).Scan(&existing); err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	if existing || message.Sequence <= lastSequence {
		return AgentMessageDisposition{LastSequence: lastSequence, Duplicate: true}, AgentCommand{ID: input.CommandID}, tx.Commit(ctx)
	}
	if message.Sequence > lastSequence+1 {
		return AgentMessageDisposition{LastSequence: lastSequence, Gap: true}, AgentCommand{}, tx.Commit(ctx)
	}
	var command AgentCommand
	err = tx.QueryRow(ctx, `SELECT id,cluster_id,agent_id,operation_id,type,namespace,payload,expected_resource_version,status,delivery_attempts,lease_until,deadline,completed_at,result,error,resource_version,created_at,updated_at FROM agent_commands WHERE id=$1 AND cluster_id=$2 AND agent_id=$3 FOR UPDATE`, input.CommandID, message.ClusterID, message.AgentID).Scan(&command.ID, &command.ClusterID, &command.AgentID, &command.OperationID, &command.Type, &command.Namespace, &command.Payload, &command.ExpectedResourceVersion, &command.Status, &command.DeliveryAttempts, &command.LeaseUntil, &command.Deadline, &command.CompletedAt, &command.Result, &command.Error, &command.ResourceVersion, &command.CreatedAt, &command.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentMessageDisposition{}, AgentCommand{}, ErrAgentMessageState
	}
	if err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	if command.Type == "get_release_logs.v1" && len(input.Result) > 160*1024 {
		return AgentMessageDisposition{}, AgentCommand{}, ErrAgentMessageState
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_inbound_messages(message_id,cluster_id,agent_id,connection_id,sequence,payload_kind,sent_at) VALUES($1,$2,$3,$4,$5,'command_receipt',$6)`, message.MessageID, message.ClusterID, message.AgentID, message.ConnectionID, message.Sequence, nullableAgentTime(message.SentAt)); err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE agent_registrations SET last_sequence=$1,connection_expires_at=now()+interval '15 seconds',updated_at=now(),resource_version=resource_version+1 WHERE cluster_id=$2 AND agent_id=$3 AND connection_id=$4`, message.Sequence, message.ClusterID, message.AgentID, message.ConnectionID); err != nil {
		return AgentMessageDisposition{}, AgentCommand{}, err
	}
	// A pause can fence a command after it was delivered but before its receipt
	// arrives. The late receipt must advance the Agent sequence so the stream can
	// continue, but it must never resurrect a cancelled/expired command or mutate
	// the paused Release.
	if command.Status == "queued" || command.Status == "leased" {
		if _, err = tx.Exec(ctx, `INSERT INTO agent_command_receipts(message_id,command_id,status,result,error) VALUES($1,$2,$3,$4,$5) ON CONFLICT(command_id) DO NOTHING`, message.MessageID, command.ID, input.Status, nullJSON(input.Result), nullJSON(input.Error)); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		err = tx.QueryRow(ctx, `UPDATE agent_commands SET status=$1,result=$2,error=$3,completed_at=now(),lease_until=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$4 RETURNING status,completed_at,result,error,resource_version,updated_at`, input.Status, nullJSON(input.Result), nullJSON(input.Error), command.ID).Scan(&command.Status, &command.CompletedAt, &command.Result, &command.Error, &command.ResourceVersion, &command.UpdatedAt)
		if err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		operationStatus := map[string]string{"succeeded": "succeeded", "failed": "failed"}[input.Status]
		operationResult := agentOperationResult(command.Type, input.Result)
		if _, err = tx.Exec(ctx, `UPDATE operations SET status=$1,progress=100,result=$2,error=$3,updated_at=now() WHERE id=$4`, operationStatus, nullJSON(operationResult), nullJSON(input.Error), command.OperationID); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		var eventSequence int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(max(sequence),0)+1 FROM operation_events WHERE operation_id=$1`, command.OperationID).Scan(&eventSequence); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,$2,$3,100,$4)`, command.OperationID, eventSequence, operationStatus, "Agent command "+input.Status); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'agent_command',$2,$3,jsonb_build_object('cluster_id',$4::text,'agent_id',$5::text,'status',$6::text))`, uuid.NewString(), command.ID, "agent_command."+input.Status+".v1", command.ClusterID, command.AgentID, input.Status); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		if err = applyReleaseCommandOutcome(ctx, tx, command, input.Status, input.Error); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		if err = applyExposureCommandOutcome(ctx, tx, command, input.Status, input.Error); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
		if err = applyVolumeCommandOutcome(ctx, tx, command, input.Status); err != nil {
			return AgentMessageDisposition{}, AgentCommand{}, err
		}
	}
	return AgentMessageDisposition{LastSequence: message.Sequence}, command, tx.Commit(ctx)
}

func allowedAgentCommandType(value string) bool {
	return value == "ping.v1" || value == "resync.v1"
}

func jsonOrNullValid(value json.RawMessage) bool { return len(value) == 0 || json.Valid(value) }
func nullJSON(value json.RawMessage) any {
	if len(value) == 0 {
		return nil
	}
	return value
}
