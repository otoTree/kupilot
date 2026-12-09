//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestAgentConnectionStateSurvivesReconnectAndRejectsSequenceGaps(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool}
	clusterID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','integration','awaiting_agent')`, clusterID, "agent-state-"+clusterID[:8]); err != nil {
		t.Fatal(err)
	}
	defer cleanupAgentRegistrationTest(t, pool, clusterID)

	connectionOne := uuid.NewString()
	last, err := store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: "agent-state", CertificateSerial: "01ab", ConnectionID: connectionOne, MessageID: uuid.NewString(), ProtocolVersion: "v1", AgentVersion: "test-v1"})
	if err != nil || last != 0 {
		t.Fatalf("open first connection: last=%d err=%v", last, err)
	}
	messageOneID := uuid.NewString()
	first, err := store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionOne, MessageID: messageOneID, Sequence: 1, PayloadKind: "heartbeat", AgentVersion: "test-v1", KubernetesVersion: "v1.32.0"})
	if err != nil || first.LastSequence != 1 || first.Duplicate || first.Gap {
		t.Fatalf("record first heartbeat: %s err=%v", first, err)
	}
	duplicate, err := store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionOne, MessageID: messageOneID, Sequence: 1, PayloadKind: "heartbeat"})
	if err != nil || !duplicate.Duplicate || duplicate.LastSequence != 1 {
		t.Fatalf("durable message_id duplicate not detected: %s err=%v", duplicate, err)
	}
	gap, err := store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionOne, MessageID: uuid.NewString(), Sequence: 3, PayloadKind: "heartbeat"})
	if err != nil || !gap.Gap || gap.LastSequence != 1 {
		t.Fatalf("sequence gap advanced the cursor: %s err=%v", gap, err)
	}
	second, err := store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionOne, MessageID: uuid.NewString(), Sequence: 2, PayloadKind: "heartbeat"})
	if err != nil || second.LastSequence != 2 {
		t.Fatalf("record recovered sequence: %s err=%v", second, err)
	}
	if err = store.CloseAgentConnection(ctx, clusterID, "agent-state", connectionOne); err != nil {
		t.Fatal(err)
	}

	connectionTwo := uuid.NewString()
	last, err = store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: "agent-state", CertificateSerial: "02cd", ConnectionID: connectionTwo, MessageID: uuid.NewString(), ProtocolVersion: "v1", AgentVersion: "test-v2"})
	if err != nil || last != 2 {
		t.Fatalf("reconnect did not restore sequence: last=%d err=%v", last, err)
	}
	if err = store.CloseAgentConnection(ctx, clusterID, "agent-state", connectionOne); err != nil {
		t.Fatal(err)
	}
	third, err := store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionTwo, MessageID: uuid.NewString(), Sequence: 3, PayloadKind: "heartbeat", AgentVersion: "test-v2", KubernetesVersion: "v1.33.0"})
	if err != nil || third.LastSequence != 3 {
		t.Fatalf("record heartbeat after reconnect: %s err=%v", third, err)
	}
	if _, err = store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: "different-agent", CertificateSerial: "03ef", ConnectionID: uuid.NewString(), MessageID: uuid.NewString(), ProtocolVersion: "v1"}); !errors.Is(err, platform.ErrAgentMessageState) {
		t.Fatalf("cluster identity was replaced by a different Agent: %v", err)
	}

	var status, agentVersion, kubernetesVersion, storedAgentID, clusterStatus string
	var storedLast, messages int64
	if err = pool.QueryRow(ctx, `SELECT ar.status,ar.last_sequence,ar.agent_version,ar.kubernetes_version,c.agent_id,c.status,(SELECT count(*) FROM agent_inbound_messages WHERE cluster_id=ar.cluster_id) FROM agent_registrations ar JOIN clusters c ON c.id=ar.cluster_id WHERE ar.cluster_id=$1`, clusterID).Scan(&status, &storedLast, &agentVersion, &kubernetesVersion, &storedAgentID, &clusterStatus, &messages); err != nil {
		t.Fatal(err)
	}
	if status != "connected" || storedLast != 3 || agentVersion != "test-v2" || kubernetesVersion != "v1.33.0" || storedAgentID != "agent-state" || clusterStatus != "ready" || messages != 5 {
		t.Fatalf("unexpected durable Agent state: status=%s last=%d agent=%s kubernetes=%s cluster_agent=%s cluster_status=%s messages=%d", status, storedLast, agentVersion, kubernetesVersion, storedAgentID, clusterStatus, messages)
	}
	connections, err := store.ListAgentConnections(ctx, identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}, clusterID)
	if err != nil || len(connections) != 1 || connections[0].LastSequence != 3 || connections[0].Status != "connected" {
		t.Fatalf("operator Agent connection projection failed: %+v %v", connections, err)
	}

	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	commandRequest := testCommand("agent-command-create")
	submission, err := store.CreateAgentCommand(ctx, principal, clusterID, "agent-state", "ping.v1", "", json.RawMessage(`{}`), 0, time.Minute, commandRequest)
	if err != nil || submission.Command.Status != "queued" || submission.Operation.Status != "pending" {
		t.Fatalf("queue Agent command: %+v %v", submission, err)
	}
	replayedSubmission, err := store.CreateAgentCommand(ctx, principal, clusterID, "agent-state", "ping.v1", "", json.RawMessage(`{}`), 0, time.Minute, commandRequest)
	if err != nil || replayedSubmission.Command.ID != submission.Command.ID {
		t.Fatalf("Agent command idempotency replay failed: %+v %v", replayedSubmission, err)
	}
	claimed, found, err := store.ClaimAgentCommand(ctx, clusterID, "agent-state")
	if err != nil || !found || claimed.ID != submission.Command.ID || claimed.DeliveryAttempts != 1 {
		t.Fatalf("claim Agent command: %+v found=%v err=%v", claimed, found, err)
	}
	if _, found, err = store.ClaimAgentCommand(ctx, clusterID, "agent-state"); err != nil || found {
		t.Fatalf("leased command was delivered concurrently: found=%v err=%v", found, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE agent_commands SET lease_until=now()-interval '1 second' WHERE id=$1`, claimed.ID); err != nil {
		t.Fatal(err)
	}
	reclaimed, found, err := store.ClaimAgentCommand(ctx, clusterID, "agent-state")
	if err != nil || !found || reclaimed.ID != claimed.ID || reclaimed.DeliveryAttempts != 2 {
		t.Fatalf("expired lease did not redeliver the same command: %+v found=%v err=%v", reclaimed, found, err)
	}
	receiptMessageID := uuid.NewString()
	disposition, completed, err := store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionTwo, MessageID: receiptMessageID, Sequence: 4, PayloadKind: "command_receipt"}, CommandID: reclaimed.ID, Status: "succeeded", Result: json.RawMessage(`{"pong":true,"execution_count":1}`)})
	if err != nil || disposition.LastSequence != 4 || completed.Status != "succeeded" {
		t.Fatalf("complete Agent command: disposition=%s command=%+v err=%v", disposition, completed, err)
	}
	duplicateReceipt, _, err := store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionTwo, MessageID: receiptMessageID, Sequence: 4, PayloadKind: "command_receipt"}, CommandID: reclaimed.ID, Status: "succeeded", Result: json.RawMessage(`{"pong":true,"execution_count":1}`)})
	if err != nil || !duplicateReceipt.Duplicate || duplicateReceipt.LastSequence != 4 {
		t.Fatalf("duplicate receipt was not idempotent: %s err=%v", duplicateReceipt, err)
	}
	commands, err := store.ListAgentCommands(ctx, principal, clusterID)
	if err != nil || len(commands) != 1 || commands[0].Status != "succeeded" || commands[0].DeliveryAttempts != 2 {
		t.Fatalf("Agent command projection failed: %+v %v", commands, err)
	}
	var operationStatus string
	var receipts, completionEvents int
	if err = pool.QueryRow(ctx, `SELECT status,(SELECT count(*) FROM agent_command_receipts WHERE command_id=$1),(SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='agent_command.succeeded.v1') FROM operations WHERE id=$2`, submission.Command.ID, submission.Operation.ID).Scan(&operationStatus, &receipts, &completionEvents); err != nil {
		t.Fatal(err)
	}
	if operationStatus != "succeeded" || receipts != 1 || completionEvents != 1 {
		t.Fatalf("command terminal evidence mismatch: operation=%s receipts=%d outbox=%d", operationStatus, receipts, completionEvents)
	}
	failureSubmission, err := store.CreateAgentCommand(ctx, principal, clusterID, "agent-state", "resync.v1", "", json.RawMessage(`{}`), 0, time.Minute, testCommand("agent-command-failure"))
	if err != nil {
		t.Fatal(err)
	}
	failedCommand, found, err := store.ClaimAgentCommand(ctx, clusterID, "agent-state")
	if err != nil || !found || failedCommand.ID != failureSubmission.Command.ID {
		t.Fatalf("claim failure command: %+v found=%v err=%v", failedCommand, found, err)
	}
	_, failedCommand, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-state", ConnectionID: connectionTwo, MessageID: uuid.NewString(), Sequence: 5, PayloadKind: "command_receipt"}, CommandID: failedCommand.ID, Status: "failed", Error: json.RawMessage(`{"code":"RESYNC_REJECTED"}`)})
	if err != nil || failedCommand.Status != "failed" {
		t.Fatalf("failed receipt did not close the command: %+v %v", failedCommand, err)
	}
	if err = pool.QueryRow(ctx, `SELECT status FROM operations WHERE id=$1`, failureSubmission.Operation.ID).Scan(&operationStatus); err != nil || operationStatus != "failed" {
		t.Fatalf("failed command Operation mismatch: %s %v", operationStatus, err)
	}
	expiringSubmission, err := store.CreateAgentCommand(ctx, principal, clusterID, "agent-state", "ping.v1", "", json.RawMessage(`{}`), 0, 10*time.Second, testCommand("agent-command-expiry"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE agent_commands SET deadline=now()-interval '1 second' WHERE id=$1`, expiringSubmission.Command.ID); err != nil {
		t.Fatal(err)
	}
	if _, found, err = store.ClaimAgentCommand(ctx, clusterID, "agent-state"); err != nil || found {
		t.Fatalf("expired command was delivered: found=%v err=%v", found, err)
	}
	if err = pool.QueryRow(ctx, `SELECT status FROM operations WHERE id=$1`, expiringSubmission.Operation.ID).Scan(&operationStatus); err != nil || operationStatus != "failed" {
		t.Fatalf("expired command Operation mismatch: %s %v", operationStatus, err)
	}
}
