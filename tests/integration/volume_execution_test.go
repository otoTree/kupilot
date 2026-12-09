//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestDynamicVolumeProvisioningPersistsBoundStateWithoutTenantLeakage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	suffix := uuid.NewString()[:8]
	clusterID, projectID, environmentID, applicationID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	artifactID, targetID, reservationID, releaseID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	quotaID := uuid.NewString()
	agentID, connectionID := "volume-agent-"+suffix, uuid.NewString()

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status,agent_id) VALUES($1,$2,'external','v1.32.0','cn-test','ready',$3)`, clusterID, "volume-cluster-"+suffix, agentID)
	mustExec(`INSERT INTO projects(id,tenant_id,name,slug) VALUES($1,$2,$3,$4)`, projectID, principal.TenantID, "卷测试", "volume-"+suffix)
	mustExec(`INSERT INTO environments(id,tenant_id,project_id,name,type) VALUES($1,$2,$3,'卷环境','test')`, environmentID, principal.TenantID, projectID)
	mustExec(`INSERT INTO applications(id,tenant_id,project_id,name,slug,workload_kind) VALUES($1,$2,$3,'卷应用',$4,'Deployment')`, applicationID, principal.TenantID, projectID, "volume-app-"+suffix)
	mustExec(`INSERT INTO artifacts(id,tenant_id,application_id,image_repository,image_digest) VALUES($1,$2,$3,'registry.test/volume',$4)`, artifactID, principal.TenantID, applicationID, "sha256:"+strings.Repeat("a", 64))
	mustExec(`INSERT INTO placement_targets(id,tenant_id,environment_id,cluster_id,region,capabilities,status,cpu_millis,memory_bytes,replicas) VALUES($1,$2,$3,$4,'cn-test','{}','available',1000,$5,2)`, targetID, principal.TenantID, environmentID, clusterID, int64(2<<30))
	mustExec(`INSERT INTO quota_policies(id,tenant_id,environment_id,cpu_millis,memory_bytes,replicas) VALUES($1,$2,$3,1000,$4,2)`, quotaID, principal.TenantID, environmentID, int64(2<<30))
	mustExec(`INSERT INTO placement_reservations(id,tenant_id,target_id,resources,status,expires_at,committed_at,cpu_millis,memory_bytes,replicas) VALUES($1,$2,$3,'{}','committed',now()+interval '1 hour',now(),250,$4,1)`, reservationID, principal.TenantID, targetID, int64(256<<20))
	mustExec(`INSERT INTO releases(id,tenant_id,application_id,environment_id,artifact_id,revision,status,requested_by,reservation_id,desired_spec) VALUES($1,$2,$3,$4,$5,1,'observing',$6,$7,'{"replicas":1}')`, releaseID, principal.TenantID, applicationID, environmentID, artifactID, principal.UserID, reservationID)
	mustExec(`UPDATE placement_reservations SET release_id=$1 WHERE id=$2`, releaseID, reservationID)
	mustExec(`INSERT INTO agent_registrations(id,cluster_id,agent_id,protocol_version,certificate_serial,status,last_sequence,connection_id,connected_at,connection_expires_at) VALUES($1,$2,$3,'v1','integration','connected',0,$4,now(),now()+interval '1 minute')`, uuid.NewString(), clusterID, agentID, connectionID)

	var volumeIDs []string
	var profileID string
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM volume_bindings WHERE volume_id=ANY($1)`, volumeIDs)
		_, _ = pool.Exec(cleanupCtx, `UPDATE application_volumes SET command_id=NULL,operation_id=NULL WHERE id=ANY($1)`, volumeIDs)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_command_receipts WHERE command_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM operation_events WHERE operation_id IN (SELECT operation_id FROM agent_commands WHERE cluster_id=$1)`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `WITH deleted AS (DELETE FROM agent_commands WHERE cluster_id=$1 RETURNING operation_id) DELETE FROM operations WHERE id IN (SELECT operation_id FROM deleted)`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_inbound_messages WHERE cluster_id=$1`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_resource_snapshots WHERE cluster_id=$1`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM cluster_resource_summaries WHERE cluster_id=$1`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_registrations WHERE cluster_id=$1`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE resource_id=ANY($1) OR resource_id=$2`, volumeIDs, nullableUUID(profileID))
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM outbox_events WHERE aggregate_id=ANY($1) OR aggregate_id=$2`, volumeIDs, nullableUUID(profileID))
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM application_volumes WHERE id=ANY($1)`, volumeIDs)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM storage_profiles WHERE id=$1`, nullableUUID(profileID))
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM releases WHERE application_id=$1)`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM releases WHERE application_id=$1)`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `UPDATE releases SET reservation_id=NULL,command_id=NULL WHERE application_id=$1`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM placement_reservations WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1) OR id=$2`, applicationID, reservationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM release_snapshots WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM releases WHERE application_id=$1`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM quota_policies WHERE id=$1`, quotaID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM placement_targets WHERE id=$1`, targetID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM artifacts WHERE id=$1`, artifactID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM applications WHERE id=$1`, applicationID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM environments WHERE id=$1`, environmentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM projects WHERE id=$1`, projectID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM clusters WHERE id=$1`, clusterID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM idempotency_records WHERE idempotency_key LIKE 'integration-volume-%'`)
	})

	discovery := platform.AgentResourceBatchInput{
		Message:      platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 1, PayloadKind: "resource_batch"},
		FullSnapshot: true, SnapshotID: "sha256:volume-storage-" + suffix,
		Resources: []platform.AgentResourceSummaryInput{{APIVersion: "storage.k8s.io/v1", Kind: "StorageClass", Name: "standard", UID: "storage-" + suffix, ResourceVersion: "1", Summary: json.RawMessage(`{"provisioner":"rancher.io/local-path","reclaim_policy":"Delete","volume_binding_mode":"WaitForFirstConsumer","allow_expansion":true,"access_modes":["RWO"]}`)}},
	}
	if _, err := store.RecordAgentResourceBatch(ctx, discovery); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.ListStorageProfiles(ctx, principal, environmentID)
	if err != nil || len(profiles) != 1 || profiles[0].StorageClass != "standard" {
		t.Fatalf("tenant StorageProfile listing failed: %+v err=%v", profiles, err)
	}
	profile := profiles[0]
	profileID = profile.ID
	encodedProfiles, _ := json.Marshal(profiles)
	if strings.Contains(string(encodedProfiles), clusterID) {
		t.Fatalf("StorageProfile projection leaked cluster identity: %s", encodedProfiles)
	}

	volume, err := store.CreateVolume(ctx, principal, platform.ApplicationVolume{ApplicationID: applicationID, EnvironmentID: environmentID, Name: "data", Type: "dynamic", CapacityBytes: 1 << 30, AccessMode: "RWO", MountPath: "/data", StorageProfileID: &profile.ID, RetentionPolicy: "retain"}, testCommand("volume-create"))
	if err != nil {
		t.Fatal(err)
	}
	volumeIDs = append(volumeIDs, volume.ID)
	submission, err := store.ProvisionVolume(ctx, principal, volume.ID, testCommand("volume-provision"))
	if err != nil || submission.Volume.Status != "provisioning" || submission.Operation.Status != "pending" {
		t.Fatalf("volume provisioning was not queued: %+v err=%v", submission, err)
	}
	command, found, err := store.ClaimAgentCommand(ctx, clusterID, agentID)
	if err != nil || !found || command.Type != "apply_volume.v1" {
		t.Fatalf("volume command was not deliverable: %+v found=%v err=%v", command, found, err)
	}
	claimUID := uuid.NewString()
	result, _ := json.Marshal(map[string]any{"volume_id": volume.ID, "status": "bound", "capacity_bytes": int64(1 << 30), "access_mode": "RWO", "claim_uid": claimUID, "execution_count": 1})
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 2, PayloadKind: "command_receipt"}, CommandID: command.ID, Status: "succeeded", Result: result}); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil || len(items) != 1 || items[0].Status != "bound" {
		t.Fatalf("bound volume was not projected: %+v err=%v", items, err)
	}
	operation, err := store.GetOperation(ctx, principal, submission.Operation.ID)
	if err != nil || operation.Status != "succeeded" {
		t.Fatalf("volume Operation did not complete: %+v err=%v", operation, err)
	}
	encodedOperation, _ := json.Marshal(operation)
	for _, forbidden := range []string{clusterID, command.Namespace, claimUID, "pvc_name", "claim_uid"} {
		if strings.Contains(string(encodedOperation), forbidden) {
			t.Fatalf("tenant Operation leaked %q: %s", forbidden, encodedOperation)
		}
	}
	var bindingStatus string
	if err = pool.QueryRow(ctx, `SELECT status FROM volume_bindings WHERE volume_id=$1`, volume.ID).Scan(&bindingStatus); err != nil || bindingStatus != "bound" {
		t.Fatalf("VolumeBinding was not persisted: status=%s err=%v", bindingStatus, err)
	}

	existing, err := store.CreateVolume(ctx, principal, platform.ApplicationVolume{ApplicationID: applicationID, EnvironmentID: environmentID, Name: "shared-data", Type: "existing", CapacityBytes: 2 << 30, AccessMode: "RWX", MountPath: "/shared", ExistingClaim: "shared-data", RetentionPolicy: "retain"}, testCommand("volume-existing-create"))
	if err != nil {
		t.Fatal(err)
	}
	volumeIDs = append(volumeIDs, existing.ID)
	existingSubmission, err := store.ProvisionVolume(ctx, principal, existing.ID, testCommand("volume-existing-provision"))
	if err != nil || existingSubmission.Volume.Status != "provisioning" {
		t.Fatalf("existing PVC validation was not queued: %+v err=%v", existingSubmission, err)
	}
	existingCommand, found, err := store.ClaimAgentCommand(ctx, clusterID, agentID)
	if err != nil || !found || existingCommand.Type != "bind_existing_volume.v1" {
		t.Fatalf("existing PVC command was not deliverable: %+v found=%v err=%v", existingCommand, found, err)
	}
	existingUID := uuid.NewString()
	existingResult, _ := json.Marshal(map[string]any{"volume_id": existing.ID, "status": "bound", "capacity_bytes": int64(2 << 30), "access_mode": "RWX", "claim_uid": existingUID, "execution_count": 1})
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 3, PayloadKind: "command_receipt"}, CommandID: existingCommand.ID, Status: "succeeded", Result: existingResult}); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil || len(items) != 2 || items[0].Status != "bound" || items[1].Status != "bound" {
		t.Fatalf("existing PVC was not bound: %+v err=%v", items, err)
	}
	existingOperation, err := store.GetOperation(ctx, principal, existingSubmission.Operation.ID)
	if err != nil || existingOperation.Status != "succeeded" {
		t.Fatalf("existing PVC Operation did not complete: %+v err=%v", existingOperation, err)
	}
	encodedExistingOperation, _ := json.Marshal(existingOperation)
	for _, forbidden := range []string{clusterID, existingCommand.Namespace, existingUID, "claim_uid"} {
		if strings.Contains(string(encodedExistingOperation), forbidden) {
			t.Fatalf("existing PVC Operation leaked %q: %s", forbidden, encodedExistingOperation)
		}
	}

	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	var dynamic platform.ApplicationVolume
	for _, item := range items {
		if item.ID == volume.ID {
			dynamic = item
		}
	}
	if _, err = store.ExpandVolume(ctx, principal, volume.ID, 1<<30, dynamic.ResourceVersion, testCommand("volume-expand-shrink")); !errors.Is(err, platform.ErrStateConflict) {
		t.Fatalf("equal-size PVC expansion was accepted: %v", err)
	}
	expansion, err := store.ExpandVolume(ctx, principal, volume.ID, 2<<30, dynamic.ResourceVersion, testCommand("volume-expand"))
	if err != nil || expansion.Volume.ExpansionStatus != "expanding" || expansion.Operation.Status != "pending" {
		t.Fatalf("volume expansion was not queued: %+v err=%v", expansion, err)
	}
	expandCommand, found, err := store.ClaimAgentCommand(ctx, clusterID, agentID)
	if err != nil || !found || expandCommand.Type != "expand_volume.v1" {
		t.Fatalf("volume expansion command was not deliverable: %+v found=%v err=%v", expandCommand, found, err)
	}
	expandResult, _ := json.Marshal(map[string]any{"volume_id": volume.ID, "status": "expanded", "capacity_bytes": int64(2 << 30), "execution_count": 1})
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 4, PayloadKind: "command_receipt"}, CommandID: expandCommand.ID, Status: "succeeded", Result: expandResult}); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == volume.ID && (item.CapacityBytes != 2<<30 || item.RequestedCapacityBytes != 2<<30 || item.ObservedCapacityBytes != 2<<30 || item.ExpansionStatus != "succeeded") {
			t.Fatalf("expanded capacity was not observable: %+v", item)
		}
	}
	expansionOperation, err := store.GetOperation(ctx, principal, expansion.Operation.ID)
	if err != nil || expansionOperation.Status != "succeeded" || strings.Contains(string(expansionOperation.Result), clusterID) {
		t.Fatalf("volume expansion Operation failed or leaked placement: %+v err=%v", expansionOperation, err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == volume.ID {
			dynamic = item
		}
	}
	failedExpansion, err := store.ExpandVolume(ctx, principal, volume.ID, 3<<30, dynamic.ResourceVersion, testCommand("volume-expand-failure"))
	if err != nil {
		t.Fatal(err)
	}
	failedCommand, found, err := store.ClaimAgentCommand(ctx, clusterID, agentID)
	if err != nil || !found || failedCommand.Type != "expand_volume.v1" {
		t.Fatalf("failed expansion command was not deliverable: %+v found=%v err=%v", failedCommand, found, err)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 5, PayloadKind: "command_receipt"}, CommandID: failedCommand.ID, Status: "failed", Error: json.RawMessage(`{"code":"EXPAND_VOLUME_FAILED"}`)}); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == volume.ID && (item.CapacityBytes != 2<<30 || item.ObservedCapacityBytes != 2<<30 || item.RequestedCapacityBytes != 3<<30 || item.ExpansionStatus != "failed") {
			t.Fatalf("failed expansion state was not observable without changing effective capacity: %+v", item)
		}
	}
	failedOperation, err := store.GetOperation(ctx, principal, failedExpansion.Operation.ID)
	if err != nil || failedOperation.Status != "failed" {
		t.Fatalf("failed expansion Operation was not terminal: %+v err=%v", failedOperation, err)
	}

	mountDesired := json.RawMessage(`{"placement_target_id":"` + targetID + `","cpu_millis":100,"memory_bytes":67108864,"replicas":1,"required_capabilities":{}}`)
	mountedRelease, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: applicationID, EnvironmentID: environmentID, ArtifactID: artifactID, DesiredSpec: mountDesired}, testCommand("volume-mounted-release"))
	if err != nil {
		t.Fatal(err)
	}
	var configRefs json.RawMessage
	if err = pool.QueryRow(ctx, `SELECT config_refs FROM release_snapshots WHERE release_id=$1`, mountedRelease.ID).Scan(&configRefs); err != nil {
		t.Fatal(err)
	}
	var snapshotVolumes []map[string]any
	if json.Unmarshal(configRefs, &snapshotVolumes) != nil || len(snapshotVolumes) != 2 {
		t.Fatalf("bound volumes were not frozen into the Release Snapshot: %s", configRefs)
	}
	if _, err = store.TransitionRelease(ctx, principal, mountedRelease.ID, "submit", testCommand("volume-mounted-submit")); err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRelease(ctx, principal, mountedRelease.ID, "execute", testCommand("volume-mounted-execute")); err != nil {
		t.Fatal(err)
	}
	mustExec(`UPDATE releases SET worker_owner='volume-mount-worker',worker_lease_expires_at=now()+interval '1 day' WHERE id=$1`, mountedRelease.ID)
	work, found, err := store.ClaimNextReleaseWork(ctx, "volume-mount-worker", time.Minute)
	if err != nil || !found || work.ReleaseID != mountedRelease.ID {
		t.Fatalf("volume-mounted Release was not claimable: %+v found=%v err=%v", work, found, err)
	}
	var applyPayload struct {
		Volumes []map[string]any `json:"volumes"`
	}
	if json.Unmarshal(work.Payload, &applyPayload) != nil || len(applyPayload.Volumes) != 2 {
		t.Fatalf("Release Worker omitted immutable volume mounts: %s", work.Payload)
	}
	if _, err = store.EnqueueReleaseApply(ctx, work, time.Minute); err != nil {
		t.Fatal(err)
	}
	multiReplica := json.RawMessage(`{"placement_target_id":"` + targetID + `","cpu_millis":100,"memory_bytes":67108864,"replicas":2,"required_capabilities":{}}`)
	if _, err = store.CreateRelease(ctx, principal, platform.Release{ApplicationID: applicationID, EnvironmentID: environmentID, ArtifactID: artifactID, DesiredSpec: multiReplica}, testCommand("volume-mounted-rwo-reject")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("future multi-replica Release accepted a bound RWO volume: %v", err)
	}

	mustExec(`UPDATE releases SET desired_spec='{"replicas":2}' WHERE id=$1`, releaseID)
	second, err := store.CreateVolume(ctx, principal, platform.ApplicationVolume{ApplicationID: applicationID, EnvironmentID: environmentID, Name: "single-writer", Type: "dynamic", CapacityBytes: 1 << 30, AccessMode: "RWO", MountPath: "/single", StorageProfileID: &profile.ID, RetentionPolicy: "retain"}, testCommand("volume-rwo-create"))
	if err != nil {
		t.Fatal(err)
	}
	volumeIDs = append(volumeIDs, second.ID)
	if _, err = store.ProvisionVolume(ctx, principal, second.ID, testCommand("volume-rwo-provision")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("RWO multi-replica release was accepted: %v", err)
	}

	// Retire the unexecuted mount fixture so permanent deletion cannot race a
	// nonterminal immutable Release that still references the PVC.
	mustExec(`UPDATE agent_commands SET status='cancelled',completed_at=now() WHERE type='apply_release.v1' AND payload->>'release_id'=$1`, mountedRelease.ID)
	mustExec(`UPDATE operations SET status='cancelled',progress=100 WHERE id IN (SELECT operation_id FROM agent_commands WHERE type='apply_release.v1' AND payload->>'release_id'=$1)`, mountedRelease.ID)
	mustExec(`UPDATE releases SET status='failed',worker_owner=NULL,worker_lease_expires_at=NULL WHERE id=$1`, mountedRelease.ID)
	mustExec(`UPDATE placement_reservations SET status='released',released_at=now() WHERE release_id=$1`, mountedRelease.ID)
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == volume.ID {
			dynamic = item
		}
	}
	if _, err = store.DetachVolume(ctx, principal, volume.ID, dynamic.ResourceVersion-1, testCommand("volume-detach-stale")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("stale volume detach was accepted: %v", err)
	}
	detached, err := store.DetachVolume(ctx, principal, volume.ID, dynamic.ResourceVersion, testCommand("volume-detach"))
	if err != nil || detached.Status != "detached" || detached.DetachedAt == nil {
		t.Fatalf("Retain detach failed: %+v err=%v", detached, err)
	}
	var bindingLifecycle string
	if err = pool.QueryRow(ctx, `SELECT status FROM volume_bindings WHERE volume_id=$1`, volume.ID).Scan(&bindingLifecycle); err != nil || bindingLifecycle != "retained" {
		t.Fatalf("detached PVC binding was not retained: status=%s err=%v", bindingLifecycle, err)
	}
	afterDetachRelease, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: applicationID, EnvironmentID: environmentID, ArtifactID: artifactID, DesiredSpec: mountDesired}, testCommand("volume-after-detach-release"))
	if err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT config_refs FROM release_snapshots WHERE release_id=$1`, afterDetachRelease.ID).Scan(&configRefs); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(configRefs, &snapshotVolumes) != nil || len(snapshotVolumes) != 1 || snapshotVolumes[0]["volume_id"] != existing.ID {
		t.Fatalf("future Release did not exclude the detached volume: %s", configRefs)
	}
	var deleteCommands int
	if _, err = store.DeleteVolume(ctx, principal, volume.ID, "wrong-name", detached.ResourceVersion, testCommand("volume-delete-wrong-name")); !errors.Is(err, platform.ErrInvalidInput) {
		t.Fatalf("wrong permanent-delete confirmation was accepted: %v", err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM agent_commands WHERE type='delete_volume.v1' AND payload->>'volume_id'=$1`, volume.ID).Scan(&deleteCommands); err != nil || deleteCommands != 0 {
		t.Fatalf("wrong confirmation created a delete command: count=%d err=%v", deleteCommands, err)
	}
	deletion, err := store.DeleteVolume(ctx, principal, volume.ID, detached.Name, detached.ResourceVersion, testCommand("volume-delete"))
	if err != nil || deletion.Volume.Status != "deleting" || deletion.Operation.Status != "pending" {
		t.Fatalf("permanent volume deletion was not queued: %+v err=%v", deletion, err)
	}
	deleteCommand, found, err := store.ClaimAgentCommand(ctx, clusterID, agentID)
	if err != nil || !found || deleteCommand.Type != "delete_volume.v1" {
		t.Fatalf("permanent delete command was not deliverable: %+v found=%v err=%v", deleteCommand, found, err)
	}
	deleteResult, _ := json.Marshal(map[string]any{"volume_id": volume.ID, "status": "deleted", "execution_count": 1})
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 6, PayloadKind: "command_receipt"}, CommandID: deleteCommand.ID, Status: "succeeded", Result: deleteResult}); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == volume.ID && (item.Status != "deleted" || item.DeletedAt == nil) {
			t.Fatalf("permanently deleted volume state was not observable: %+v", item)
		}
		if item.ID == existing.ID {
			existing = item
		}
	}
	deletionOperation, err := store.GetOperation(ctx, principal, deletion.Operation.ID)
	if err != nil || deletionOperation.Status != "succeeded" || strings.Contains(string(deletionOperation.Result), clusterID) || strings.Contains(string(deletionOperation.Result), claimUID) {
		t.Fatalf("delete Operation failed or leaked physical identity: %+v err=%v", deletionOperation, err)
	}
	if _, err = store.DetachVolume(ctx, principal, existing.ID, existing.ResourceVersion, testCommand("volume-existing-detach")); err != nil {
		t.Fatal(err)
	}
	items, err = store.ListVolumes(ctx, principal, applicationID, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == existing.ID {
			existing = item
		}
	}
	if _, err = store.DeleteVolume(ctx, principal, existing.ID, existing.Name, existing.ResourceVersion, testCommand("volume-existing-delete")); !errors.Is(err, platform.ErrStateConflict) {
		t.Fatalf("platform attempted to delete a user-owned existing PVC: %v", err)
	}
	tombstone := discovery
	tombstone.FullSnapshot = false
	tombstone.Message.MessageID = uuid.NewString()
	tombstone.Message.Sequence = 7
	tombstone.Resources = []platform.AgentResourceSummaryInput{{APIVersion: "storage.k8s.io/v1", Kind: "StorageClass", Name: "standard", UID: "storage-" + suffix, ResourceVersion: "2", Summary: json.RawMessage(`{}`), Deleted: true}}
	if _, err = store.RecordAgentResourceBatch(ctx, tombstone); err != nil {
		t.Fatal(err)
	}
	profiles, err = store.ListStorageProfiles(ctx, principal, environmentID)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("deleted StorageClass remained tenant-sellable: %+v err=%v", profiles, err)
	}
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}
