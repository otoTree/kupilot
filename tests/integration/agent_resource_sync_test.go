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

func TestAgentFullResourceSnapshotIsAtomicAndSecretSafe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool}
	clusterID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','integration','ready')`, clusterID, "agent-resources-"+clusterID[:8]); err != nil {
		t.Fatal(err)
	}
	defer cleanupAgentRegistrationTest(t, pool, clusterID)
	connectionID := uuid.NewString()
	if _, err := store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: "agent-resources", CertificateSerial: "0abc", ConnectionID: connectionID, MessageID: uuid.NewString(), ProtocolVersion: "v1"}); err != nil {
		t.Fatal(err)
	}

	firstMessage := platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-resources", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 1, PayloadKind: "resource_batch"}
	first, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: firstMessage, FullSnapshot: true, SnapshotID: "sha256:first", Capabilities: json.RawMessage(`[{"name":"resource-sync","version":"v1"}]`), Resources: []platform.AgentResourceSummaryInput{
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "demo", Name: "web", UID: "deployment-1", ResourceVersion: "10", Summary: json.RawMessage(`{"desired_replicas":2,"ready_replicas":1}`)},
		{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "web-0", UID: "pod-1", ResourceVersion: "11", Summary: json.RawMessage(`{"phase":"Running","secret_references":[{"source":"env","name":"database-credentials","key":"password"}]}`)},
	}})
	if err != nil || first.LastSequence != 1 {
		t.Fatalf("persist first resource snapshot: disposition=%s err=%v", first, err)
	}
	duplicate, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: firstMessage, FullSnapshot: true, SnapshotID: "sha256:first", Resources: []platform.AgentResourceSummaryInput{{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "must-not-replace", UID: "pod-duplicate", ResourceVersion: "1", Summary: json.RawMessage(`{"phase":"Pending"}`)}}})
	if err != nil || !duplicate.Duplicate || duplicate.LastSequence != 1 {
		t.Fatalf("resource batch message replay was not idempotent: disposition=%s err=%v", duplicate, err)
	}

	forbiddenMessage := platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-resources", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 2, PayloadKind: "resource_batch"}
	_, err = store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: forbiddenMessage, FullSnapshot: true, SnapshotID: "sha256:forbidden", Resources: []platform.AgentResourceSummaryInput{{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "bad", UID: "pod-bad", ResourceVersion: "1", Summary: json.RawMessage(`{"token":"must-never-persist"}`)}}})
	if !errors.Is(err, platform.ErrAgentMessageState) {
		t.Fatalf("sensitive resource summary was accepted: %v", err)
	}

	second, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-resources", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 2, PayloadKind: "resource_batch"}, FullSnapshot: true, SnapshotID: "sha256:second", Resources: []platform.AgentResourceSummaryInput{{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "web-0", UID: "pod-1", ResourceVersion: "12", Summary: json.RawMessage(`{"phase":"Succeeded"}`)}}})
	if err != nil || second.LastSequence != 2 {
		t.Fatalf("replace full resource snapshot: disposition=%s err=%v", second, err)
	}
	var resourceCount, snapshotCount, forbiddenCount int
	var phase, snapshotID string
	if err = pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE summary::text LIKE '%must-never-persist%'),max(snapshot_id) FROM cluster_resource_summaries WHERE cluster_id=$1`, clusterID).Scan(&resourceCount, &forbiddenCount, &snapshotID); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM agent_resource_snapshots WHERE cluster_id=$1`, clusterID).Scan(&snapshotCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT summary->>'phase' FROM cluster_resource_summaries WHERE cluster_id=$1 AND kind='Pod' AND name='web-0'`, clusterID).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	if resourceCount != 1 || forbiddenCount != 0 || snapshotCount != 2 || snapshotID != "sha256:second" || phase != "Succeeded" {
		t.Fatalf("unexpected resource snapshot facts: resources=%d forbidden=%d snapshots=%d snapshot=%s phase=%s", resourceCount, forbiddenCount, snapshotCount, snapshotID, phase)
	}
	third, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-resources", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 3, PayloadKind: "resource_batch"}, FullSnapshot: false, SnapshotID: "sha256:second", Resources: []platform.AgentResourceSummaryInput{{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "web-0", UID: "pod-1", ResourceVersion: "13", Summary: json.RawMessage(`{}`), Deleted: true}}})
	if err != nil || third.LastSequence != 3 {
		t.Fatalf("persist incremental deletion tombstone: disposition=%s err=%v", third, err)
	}
	var deleted bool
	if err = pool.QueryRow(ctx, `SELECT deleted FROM cluster_resource_summaries WHERE cluster_id=$1 AND kind='Pod' AND name='web-0'`, clusterID).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("incremental deletion did not persist a tombstone")
	}
	visible, err := store.ListClusterResourceSummaries(ctx, identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}, clusterID, "Pod", "demo", false)
	if err != nil || len(visible) != 0 {
		t.Fatalf("deleted resource was visible by default: %+v %v", visible, err)
	}
	withDeleted, err := store.ListClusterResourceSummaries(ctx, identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}, clusterID, "Pod", "demo", true)
	if err != nil || len(withDeleted) != 1 || !withDeleted[0].Deleted || withDeleted[0].Name != "web-0" {
		t.Fatalf("operator tombstone projection mismatch: %+v %v", withDeleted, err)
	}
	gap, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "agent-resources", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 5, PayloadKind: "resource_batch"}, FullSnapshot: false, SnapshotID: "sha256:second", Resources: []platform.AgentResourceSummaryInput{}})
	if err != nil || !gap.Gap || gap.LastSequence != 3 {
		t.Fatalf("resource sequence gap was not reported without cursor advance: disposition=%s err=%v", gap, err)
	}
}
