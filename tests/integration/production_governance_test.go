//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestProductionGovernanceInvalidatesApprovalAndSeparatesDuties(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	admin := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	suffix := uuid.NewString()[:8]
	requester := createGovernanceIdentity(t, ctx, pool, suffix+"-requester", "ops_release")
	verifier := createGovernanceIdentity(t, ctx, pool, suffix+"-verifier", "test_verifier")
	approver := createGovernanceIdentity(t, ctx, pool, suffix+"-approver", "production_approver")
	executor := createGovernanceIdentity(t, ctx, pool, suffix+"-executor", "ops_release")

	credential, err := store.CreateCredentialProfile(ctx, admin, "governance-credential-"+suffix, "private_key", "k8s://kupilot-system/governance-"+suffix+"#key", testCommand("governance-credential"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := store.CreateHost(ctx, admin, platform.Host{Name: "governance-host-" + suffix, Address: "governance-" + suffix + ".example.test", Username: "root", CredentialProfileID: credential.ID, Region: "cn-test"}, testCommand("governance-host"))
	if err != nil {
		t.Fatal(err)
	}
	cluster, operation, err := store.CreateCluster(ctx, admin, platform.Cluster{Name: "governance-cluster-" + suffix, Distribution: "external", KubernetesVersion: "v1.32.0", Region: "cn-test"}, []string{host.ID}, testCommand("governance-cluster"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE provisioning_tasks SET status='succeeded' WHERE cluster_id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE operations SET status='succeeded',progress=100 WHERE id=$1`, operation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE clusters SET status='ready' WHERE id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, admin, "生产治理测试", "governance-"+suffix, testCommand("governance-project"))
	if err != nil {
		t.Fatal(err)
	}
	environment, err := store.CreateEnvironment(ctx, admin, project.ID, "生产环境", "production", testCommand("governance-environment"))
	if err != nil {
		t.Fatal(err)
	}
	application, err := store.CreateApplication(ctx, admin, project.ID, "生产治理应用", "governance-app-"+suffix, "Deployment", testCommand("governance-application"))
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := store.CreateArtifact(ctx, admin, platform.Artifact{ApplicationID: application.ID, ImageRepository: "registry.local/governance", ImageDigest: "sha256:" + strings.Repeat("b", 64)}, testCommand("governance-artifact"))
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.CreatePlacementTarget(ctx, admin, platform.PlacementTarget{EnvironmentID: environment.ID, ClusterID: cluster.ID, Region: "cn-test", Capabilities: []byte(`{"architecture":"amd64"}`), Capacity: platform.ResourceRequest{CPUMillis: 2000, MemoryBytes: 2 << 30, Replicas: 4}}, testCommand("governance-target"))
	if err != nil {
		t.Fatal(err)
	}
	// Keep the shared development Worker from claiming this governance-only
	// integration fixture after the final execute assertion.
	if _, err = pool.Exec(ctx, `UPDATE clusters SET status='provisioning' WHERE id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
	quota, err := store.UpsertQuotaPolicy(ctx, admin, environment.ID, platform.ResourceRequest{CPUMillis: 2000, MemoryBytes: 2 << 30, Replicas: 4}, 0, testCommand("governance-quota"))
	if err != nil {
		t.Fatal(err)
	}
	desired := []byte(fmt.Sprintf(`{"placement_target_id":%q,"cpu_millis":250,"memory_bytes":%d,"replicas":1,"required_capabilities":{"architecture":"amd64"}}`, target.ID, 256<<20))
	release, err := store.CreateRelease(ctx, requester, platform.Release{ApplicationID: application.ID, EnvironmentID: environment.ID, ArtifactID: artifact.ID, DesiredSpec: desired}, testCommand("governance-release"))
	if err != nil {
		t.Fatal(err)
	}
	var approvalIDs, verificationIDs []string
	t.Cleanup(func() {
		cleanupProductionGovernance(t, pool, []identity.Principal{requester, verifier, approver, executor}, credential.ID, host.ID, cluster.ID, operation.ID, project.ID, environment.ID, application.ID, artifact.ID, target.ID, quota.ID, release.ID, approvalIDs, verificationIDs)
	})

	if _, err = store.TransitionRelease(ctx, requester, release.ID, "submit", testCommand("governance-submit-without-gates")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("production release submitted without verification/window: %v", err)
	}
	start := time.Now().UTC().Add(-time.Minute)
	window1, err := store.SetReleaseWindow(ctx, requester, release.ID, start, start.Add(time.Hour), release.ResourceVersion, testCommand("governance-window-1"))
	if err != nil || window1.GovernanceChecksum == "" || window1.ResourceVersion <= release.ResourceVersion {
		t.Fatalf("release window was not established: %+v err=%v", window1, err)
	}
	verification1, err := store.CreateTestVerification(ctx, verifier, release.ID, "passed", "automated test suite passed", []byte(`{"suite":"kind","passed":42,"failed":0}`), testCommand("governance-verification-1"))
	if err != nil || verification1.SnapshotChecksum != window1.GovernanceChecksum {
		t.Fatalf("verification was not bound to the windowed snapshot: %+v err=%v", verification1, err)
	}
	verificationIDs = append(verificationIDs, verification1.ID)
	failedVerification, err := store.CreateTestVerification(ctx, verifier, release.ID, "failed", "latest rerun failed", []byte(`{"suite":"kind","failed":1}`), testCommand("governance-verification-failed"))
	if err != nil {
		t.Fatal(err)
	}
	verificationIDs = append(verificationIDs, failedVerification.ID)
	if _, err = store.TransitionRelease(ctx, requester, release.ID, "submit", testCommand("governance-submit-after-failed-verification")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("production release submitted after the latest verification failed: %v", err)
	}
	verification1, err = store.CreateTestVerification(ctx, verifier, release.ID, "passed", "failed rerun repaired", []byte(`{"suite":"kind","passed":43,"failed":0}`), testCommand("governance-verification-1-repaired"))
	if err != nil {
		t.Fatal(err)
	}
	verificationIDs = append(verificationIDs, verification1.ID)
	submitted1, err := store.TransitionRelease(ctx, requester, release.ID, "submit", testCommand("governance-submit-1"))
	if err != nil || submitted1.Status != "awaiting_approval" {
		t.Fatalf("verified production release was not submitted: %+v err=%v", submitted1, err)
	}
	approvals, err := store.ListApprovals(ctx, approver)
	if err != nil || len(approvals) == 0 || approvals[0].SnapshotChecksum != window1.GovernanceChecksum {
		t.Fatalf("approval was not bound to governance checksum: %+v err=%v", approvals, err)
	}
	approval1, err := store.DecideApproval(ctx, approver, approvals[0].ID, "approved", "first window approved", testCommand("governance-approve-1"))
	if err != nil || approval1.Status != "approved" {
		t.Fatalf("independent approval failed: %+v err=%v", approval1, err)
	}
	approvalIDs = append(approvalIDs, approval1.ID)

	var approvedVersion int64
	if err = pool.QueryRow(ctx, `SELECT resource_version FROM releases WHERE id=$1`, release.ID).Scan(&approvedVersion); err != nil {
		t.Fatal(err)
	}
	window2, err := store.SetReleaseWindow(ctx, requester, release.ID, start.Add(time.Minute), start.Add(90*time.Minute), approvedVersion, testCommand("governance-window-2"))
	if err != nil || window2.Status != "draft" || window2.GovernanceChecksum == window1.GovernanceChecksum {
		t.Fatalf("governance change did not return release to draft: %+v err=%v", window2, err)
	}
	var oldApprovalStatus, revokeReason string
	if err = pool.QueryRow(ctx, `SELECT status,COALESCE(revoke_reason,'') FROM approvals WHERE id=$1`, approval1.ID).Scan(&oldApprovalStatus, &revokeReason); err != nil || oldApprovalStatus != "revoked" || revokeReason != "RELEASE_GOVERNANCE_CHANGED" {
		t.Fatalf("old approval was not revoked: status=%s reason=%s err=%v", oldApprovalStatus, revokeReason, err)
	}
	if _, err = store.TransitionRelease(ctx, executor, release.ID, "execute", testCommand("governance-execute-revoked")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("release executed with revoked approval: %v", err)
	}
	verification2, err := store.CreateTestVerification(ctx, verifier, release.ID, "passed", "revalidated changed window", []byte(`{"suite":"kind","rerun":true}`), testCommand("governance-verification-2"))
	if err != nil || verification2.SnapshotChecksum != window2.GovernanceChecksum {
		t.Fatalf("changed governance was not reverified: %+v err=%v", verification2, err)
	}
	verificationIDs = append(verificationIDs, verification2.ID)
	if _, err = store.TransitionRelease(ctx, requester, release.ID, "submit", testCommand("governance-submit-2")); err != nil {
		t.Fatal(err)
	}
	approvals, err = store.ListApprovals(ctx, approver)
	if err != nil || len(approvals) < 2 || approvals[0].ID == approval1.ID || approvals[0].SnapshotChecksum != window2.GovernanceChecksum {
		t.Fatalf("new approval was not created for changed governance: %+v err=%v", approvals, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE approvals SET expires_at=now()-interval '1 second' WHERE id=$1`, approvals[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DecideApproval(ctx, approver, approvals[0].ID, "approved", "expired decision must fail", testCommand("governance-approve-expired")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("expired approval was accepted: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE approvals SET expires_at=now()+interval '1 hour' WHERE id=$1`, approvals[0].ID); err != nil {
		t.Fatal(err)
	}
	approval2, err := store.DecideApproval(ctx, approver, approvals[0].ID, "approved", "changed window approved", testCommand("governance-approve-2"))
	if err != nil {
		t.Fatal(err)
	}
	approvalIDs = append(approvalIDs, approval2.ID)
	if _, err = store.TransitionRelease(ctx, requester, release.ID, "execute", testCommand("governance-requester-self-execute")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("requester executed own production release: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE provisioning_tasks SET status='succeeded' WHERE cluster_id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE operations SET status='succeeded',progress=100 WHERE id=$1`, operation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE clusters SET status='ready' WHERE id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
	executed, err := store.TransitionRelease(ctx, executor, release.ID, "execute", testCommand("governance-independent-execute"))
	if err != nil || executed.Status != "deploying" || executed.ReservationID == nil {
		t.Fatalf("independent production execution did not start: %+v err=%v", executed, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE clusters SET status='provisioning' WHERE id=$1`, cluster.ID); err != nil {
		t.Fatal(err)
	}
}

func createGovernanceIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suffix, roleCode string) identity.Principal {
	t.Helper()
	userID, bindingID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,idp_subject,email,display_name,status) VALUES($1,$2,$3,$4,'active')`, userID, "integration-governance-"+suffix, suffix+"@example.test", suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,status) VALUES($1,$2,'active')`, identity.DevTenantID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO role_bindings(id,tenant_id,user_id,role_id) SELECT $1,$2,$3,id FROM roles WHERE tenant_id=$2 AND code=$4`, bindingID, identity.DevTenantID, userID, roleCode); err != nil {
		t.Fatal(err)
	}
	return identity.Principal{UserID: userID, TenantID: identity.DevTenantID}
}

func cleanupProductionGovernance(t *testing.T, pool *pgxpool.Pool, principals []identity.Principal, credentialID, hostID, clusterID, operationID, projectID, environmentID, applicationID, artifactID, targetID, quotaID, releaseID string, approvalIDs, verificationIDs []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	userIDs := make([]string, 0, len(principals))
	for _, principal := range principals {
		userIDs = append(userIDs, principal.UserID)
	}
	queries := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM audit_events WHERE request_id LIKE 'integration-governance-%' OR resource_id=ANY($1)`, []any{approvalIDs}},
		{`DELETE FROM outbox_events WHERE aggregate_id=ANY($1) OR aggregate_id=ANY($2) OR aggregate_id IN ($3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, []any{approvalIDs, verificationIDs, releaseID, targetID, quotaID, artifactID, applicationID, environmentID, projectID, clusterID, hostID, credentialID}},
		{`UPDATE releases SET reservation_id=NULL WHERE id=$1`, []any{releaseID}},
		{`DELETE FROM placement_reservations WHERE release_id=$1`, []any{releaseID}},
		{`DELETE FROM approvals WHERE release_id=$1`, []any{releaseID}},
		{`DELETE FROM test_verifications WHERE release_id=$1`, []any{releaseID}},
		{`DELETE FROM release_snapshots WHERE release_id=$1`, []any{releaseID}},
		{`DELETE FROM releases WHERE id=$1`, []any{releaseID}},
		{`DELETE FROM quota_policies WHERE id=$1`, []any{quotaID}},
		{`DELETE FROM placement_targets WHERE id=$1`, []any{targetID}},
		{`DELETE FROM artifacts WHERE id=$1`, []any{artifactID}},
		{`DELETE FROM provisioning_tasks WHERE cluster_id=$1`, []any{clusterID}},
		{`DELETE FROM operation_events WHERE operation_id=$1`, []any{operationID}},
		{`DELETE FROM operations WHERE id=$1`, []any{operationID}},
		{`DELETE FROM cluster_hosts WHERE cluster_id=$1`, []any{clusterID}},
		{`DELETE FROM clusters WHERE id=$1`, []any{clusterID}},
		{`DELETE FROM hosts WHERE id=$1`, []any{hostID}},
		{`DELETE FROM credential_profiles WHERE id=$1`, []any{credentialID}},
		{`DELETE FROM applications WHERE id=$1`, []any{applicationID}},
		{`DELETE FROM environments WHERE id=$1`, []any{environmentID}},
		{`DELETE FROM projects WHERE id=$1`, []any{projectID}},
		{`DELETE FROM idempotency_records WHERE idempotency_key LIKE 'integration-governance-%'`, nil},
		{`DELETE FROM role_bindings WHERE user_id=ANY($1)`, []any{userIDs}},
		{`DELETE FROM tenant_members WHERE user_id=ANY($1)`, []any{userIDs}},
		{`DELETE FROM users WHERE id=ANY($1)`, []any{userIDs}},
	}
	for _, item := range queries {
		if _, err := pool.Exec(ctx, item.query, item.args...); err != nil {
			t.Errorf("cleanup production governance fixture: %v", err)
		}
	}
}
