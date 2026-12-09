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
	"github.com/kubepilot/kubepilot/internal/provisioning"
)

type provisioningFixture struct {
	credential platform.CredentialProfile
	host       platform.Host
	cluster    platform.Cluster
	operation  platform.Operation
	taskID     string
}

type integrationExecution struct {
	output string
	err    error
}

type integrationHostExecutor struct {
	executions []integrationExecution
	calls      int
}

type simulatedProvisionerExecutor struct {
	commands []string
	delay    time.Duration
	failOn   string
}

type simulatedAgentBootstrapInstaller struct {
	installed map[string]provisioning.AgentBootstrapMaterial
	fail      bool
}

func (i *simulatedAgentBootstrapInstaller) Installed(_ context.Context, _ identity.Principal, taskID, clusterID string) (bool, error) {
	_, ok := i.installed[taskID+"/"+clusterID]
	return ok, nil
}

func (i *simulatedAgentBootstrapInstaller) Install(_ context.Context, _ identity.Principal, material provisioning.AgentBootstrapMaterial) error {
	if i.fail {
		return errors.New("simulated Agent bootstrap staging failed")
	}
	if i.installed == nil {
		i.installed = map[string]provisioning.AgentBootstrapMaterial{}
	}
	i.installed[material.TaskID+"/"+material.ClusterID] = material
	return nil
}

func (e *simulatedProvisionerExecutor) Run(ctx context.Context, _ identity.Principal, _ string, command string, _ map[string]string) (string, error) {
	e.commands = append(e.commands, command)
	if e.delay > 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(e.delay):
		}
	}
	if command == provisioning.HostPreflightCommand {
		return "os=linux\narch=amd64\nkernel=6.8.0\ncpu=4\nmemory_bytes=8589934592\nswap_bytes=0\ndisk_bytes=107374182400\nclock_offset_seconds=0\nport_6443_in_use=0\nport_9345_in_use=0\n", nil
	}
	if command == e.failOn {
		return "", errors.New("simulated host action failed")
	}
	return "simulated provisioner success", nil
}

func TestClusterProvisionerKindSimulationClosesTaskPlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "plan")
	delegate := &simulatedProvisionerExecutor{delay: 80 * time.Millisecond}
	installer := &simulatedAgentBootstrapInstaller{installed: map[string]provisioning.AgentBootstrapMaterial{}}
	provisioner := provisioning.ClusterProvisioner{
		Store: store,
		Runner: provisioning.TaskRunner{
			Store:    store,
			Executor: provisioning.PreflightExecutor{Delegate: provisioning.IsolatedExecutor{Delegate: delegate}},
		},
		WorkerID: "integration-provisioner",
		LeaseTTL: 150 * time.Millisecond,
		Handoff:  provisioning.RegistrationTokenHandoff{Store: store, Installer: installer, TTL: 5 * time.Minute},
	}
	if err := provisioner.RunTask(ctx, principal, fixture.taskID); err != nil {
		t.Fatal(err)
	}
	if len(delegate.commands) != 3 || delegate.commands[0] != provisioning.HostPreflightCommand || delegate.commands[1] != "install-rke2-server" || delegate.commands[2] != "verify-rke2-cluster" {
		t.Fatalf("unexpected simulated provisioner commands: %+v", delegate.commands)
	}
	var stepCount, succeededCount int
	if err := pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE status='succeeded') FROM provisioning_steps WHERE task_id=$1`, fixture.taskID).Scan(&stepCount, &succeededCount); err != nil {
		t.Fatal(err)
	}
	if stepCount != 3 || succeededCount != 3 {
		t.Fatalf("unexpected persisted plan state: steps=%d succeeded=%d", stepCount, succeededCount)
	}
	if err := provisioner.RunTask(ctx, principal, fixture.taskID); err != nil {
		t.Fatalf("completed plan replay failed: %v", err)
	}
	if len(delegate.commands) != 3 {
		t.Fatalf("completed plan replay executed commands: %+v", delegate.commands)
	}
	var leaseOwner *string
	if err := pool.QueryRow(ctx, `SELECT lease_owner FROM provisioning_tasks WHERE id=$1`, fixture.taskID).Scan(&leaseOwner); err != nil {
		t.Fatal(err)
	}
	if leaseOwner != nil {
		t.Fatalf("provisioner did not release task lease: %v", *leaseOwner)
	}
	var clusterStatus, hostStatus, bindingStatus string
	if err := pool.QueryRow(ctx, `SELECT c.status,h.status,ch.status FROM clusters c JOIN cluster_hosts ch ON ch.cluster_id=c.id JOIN hosts h ON h.id=ch.host_id WHERE c.id=$1`, fixture.cluster.ID).Scan(&clusterStatus, &hostStatus, &bindingStatus); err != nil {
		t.Fatal(err)
	}
	if clusterStatus != "awaiting_agent" || hostStatus != "ready" || bindingStatus != "ready" {
		t.Fatalf("successful resource outcome diverged: cluster=%s host=%s binding=%s", clusterStatus, hostStatus, bindingStatus)
	}
	var outcomeEvents int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='cluster.provisioning.succeeded.v1'`, fixture.cluster.ID).Scan(&outcomeEvents); err != nil || outcomeEvents != 1 {
		t.Fatalf("missing successful provisioning outbox event: count=%d err=%v", outcomeEvents, err)
	}
	material, ok := installer.installed[fixture.taskID+"/"+fixture.cluster.ID]
	if !ok || material.Token == "" || material.TokenID == "" {
		t.Fatalf("Agent bootstrap material was not handed off: %+v", material)
	}
	session, err := store.ExchangeAgentRegistrationToken(ctx, platform.AgentRegistrationExchange{Token: material.Token, ClusterID: fixture.cluster.ID, ExchangeID: uuid.NewString(), AgentID: "provisioned-agent-" + fixture.cluster.ID[:8], ProtocolVersion: "v1", PublicKeyFingerprint: strings.Repeat("a", 64)})
	if err != nil || session.ClusterID != fixture.cluster.ID {
		t.Fatalf("provisioned Agent token exchange failed: %+v %v", session, err)
	}
	var tokenCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_registration_tokens WHERE cluster_id=$1`, fixture.cluster.ID).Scan(&tokenCount); err != nil || tokenCount != 1 {
		t.Fatalf("replayed provisioning issued duplicate Agent tokens: count=%d err=%v", tokenCount, err)
	}
}

func TestProvisioningQueueUsesOriginalActorAndSkipsLeasedTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "queue")
	if _, err := pool.Exec(ctx, `UPDATE provisioning_tasks SET status='pending',created_at='2000-01-01T00:00:00Z' WHERE id=$1`, fixture.taskID); err != nil {
		t.Fatal(err)
	}
	item, found, err := store.NextProvisioningTask(ctx)
	if err != nil || !found || item.TaskID != fixture.taskID || item.Principal.UserID != principal.UserID || item.Principal.TenantID != principal.TenantID {
		t.Fatalf("queue did not preserve original actor context: item=%+v found=%v err=%v", item, found, err)
	}
	lease, err := store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "queue-worker", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	item, found, err = store.NextProvisioningTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if found && item.TaskID == fixture.taskID {
		t.Fatal("queue returned a task with an active lease")
	}
	if err = store.ReleaseProvisioningTaskLease(ctx, fixture.taskID, lease); err != nil {
		t.Fatal(err)
	}
	item, found, err = store.NextProvisioningTask(ctx)
	if err != nil || !found || item.TaskID != fixture.taskID {
		t.Fatalf("released task did not return to queue: item=%+v found=%v err=%v", item, found, err)
	}
}

func TestClusterProvisionerHandoffFailureRevokesTokenAndFailsTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "handoff-failure")
	installer := &simulatedAgentBootstrapInstaller{installed: map[string]provisioning.AgentBootstrapMaterial{}, fail: true}
	delegate := &simulatedProvisionerExecutor{}
	provisioner := provisioning.ClusterProvisioner{
		Store:    store,
		Runner:   provisioning.TaskRunner{Store: store, Executor: provisioning.PreflightExecutor{Delegate: provisioning.IsolatedExecutor{Delegate: delegate}}},
		WorkerID: "integration-handoff-failure",
		LeaseTTL: 2 * time.Second,
		Handoff:  provisioning.RegistrationTokenHandoff{Store: store, Installer: installer, TTL: 5 * time.Minute},
	}
	if err := provisioner.RunTask(ctx, principal, fixture.taskID); err == nil {
		t.Fatal("Agent handoff failure was reported as success")
	}
	var taskStatus, operationStatus, clusterStatus string
	if err := pool.QueryRow(ctx, `SELECT pt.status,o.status,c.status FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id JOIN clusters c ON c.id=pt.cluster_id WHERE pt.id=$1`, fixture.taskID).Scan(&taskStatus, &operationStatus, &clusterStatus); err != nil {
		t.Fatal(err)
	}
	if taskStatus != "failed" || operationStatus != "failed" || clusterStatus != "failed" {
		t.Fatalf("handoff failure left a false success: task=%s operation=%s cluster=%s", taskStatus, operationStatus, clusterStatus)
	}
	var total, active int
	if err := pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE revoked_at IS NULL AND used_at IS NULL AND expires_at>now()) FROM agent_registration_tokens WHERE cluster_id=$1`, fixture.cluster.ID).Scan(&total, &active); err != nil {
		t.Fatal(err)
	}
	if total != 1 || active != 0 {
		t.Fatalf("handoff failure left active token: total=%d active=%d", total, active)
	}
}

func TestClusterProvisionerFailureUpdatesResourcesWithoutAgentToken(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "plan-failure")
	delegate := &simulatedProvisionerExecutor{failOn: "install-rke2-server"}
	provisioner := provisioning.ClusterProvisioner{
		Store: store,
		Runner: provisioning.TaskRunner{
			Store:    store,
			Executor: provisioning.PreflightExecutor{Delegate: provisioning.IsolatedExecutor{Delegate: delegate}},
		},
		WorkerID: "integration-provisioner-failure",
		LeaseTTL: 2 * time.Second,
	}
	if err := provisioner.RunTask(ctx, principal, fixture.taskID); err == nil {
		t.Fatal("failed simulated install was reported as success")
	}
	var clusterStatus, hostStatus, bindingStatus, taskStatus, operationStatus, lastError string
	if err := pool.QueryRow(ctx, `SELECT c.status,h.status,ch.status,pt.status,o.status,COALESCE(h.last_error,'') FROM clusters c JOIN cluster_hosts ch ON ch.cluster_id=c.id JOIN hosts h ON h.id=ch.host_id JOIN provisioning_tasks pt ON pt.cluster_id=c.id JOIN operations o ON o.id=pt.operation_id WHERE c.id=$1`, fixture.cluster.ID).Scan(&clusterStatus, &hostStatus, &bindingStatus, &taskStatus, &operationStatus, &lastError); err != nil {
		t.Fatal(err)
	}
	if clusterStatus != "failed" || hostStatus != "error" || bindingStatus != "failed" || taskStatus != "failed" || operationStatus != "failed" || lastError != "PROVISIONING_EXECUTION_FAILED" {
		t.Fatalf("failed resource outcome diverged: cluster=%s host=%s binding=%s task=%s operation=%s error=%s", clusterStatus, hostStatus, bindingStatus, taskStatus, operationStatus, lastError)
	}
	var tokenCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_registration_tokens WHERE cluster_id=$1`, fixture.cluster.ID).Scan(&tokenCount); err != nil || tokenCount != 0 {
		t.Fatalf("failed provisioning created Agent token: count=%d err=%v", tokenCount, err)
	}
}

func TestProvisioningLeaseGenerationFencesStaleWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "lease")

	first, err := store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "worker-a", 2*time.Second)
	if err != nil || first.Generation != 1 {
		t.Fatalf("first lease failed: %+v %v", first, err)
	}
	if _, err = store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "worker-b", 2*time.Second); !errors.Is(err, platform.ErrProvisioningLeaseHeld) {
		t.Fatalf("held lease was stolen: %v", err)
	}
	step, err := store.ClaimProvisioningStepWithLease(ctx, fixture.taskID, 1, &fixture.host.ID, "install-rke2", first)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReleaseProvisioningTaskLease(ctx, fixture.taskID, first); err != nil {
		t.Fatal(err)
	}
	second, err := store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "worker-b", 2*time.Second)
	if err != nil || second.Generation != 2 {
		t.Fatalf("replacement lease did not fence generation: %+v %v", second, err)
	}
	if err = store.CompleteProvisioningStepWithLease(ctx, step.ID, "succeeded", "provisioning://stale", "", "", first); !errors.Is(err, platform.ErrProvisioningLeaseLost) {
		t.Fatalf("stale worker completed a step: %v", err)
	}
	if err = store.SetProvisioningTaskStatusWithLease(ctx, fixture.taskID, "succeeded", first); !errors.Is(err, platform.ErrProvisioningLeaseLost) {
		t.Fatalf("stale worker changed task status: %v", err)
	}
	if err = store.ApplyProvisioningResourceOutcome(ctx, fixture.taskID, "succeeded", "", first); !errors.Is(err, platform.ErrProvisioningLeaseLost) {
		t.Fatalf("stale worker changed cluster or host outcome: %v", err)
	}
	retry, err := store.ClaimProvisioningStepWithLease(ctx, fixture.taskID, 1, &fixture.host.ID, "install-rke2", second)
	if err != nil || retry.Attempt != 2 || retry.LeaseGeneration != second.Generation {
		t.Fatalf("replacement worker did not recover running step: %+v %v", retry, err)
	}
	if err = store.CompleteProvisioningStepWithLease(ctx, retry.ID, "succeeded", "provisioning://fresh", "", "", second); err != nil {
		t.Fatal(err)
	}
	if err = store.SetProvisioningTaskStatusWithLease(ctx, fixture.taskID, "succeeded", second); err != nil {
		t.Fatal(err)
	}
	if err = store.ReleaseProvisioningTaskLease(ctx, fixture.taskID, second); err != nil {
		t.Fatal(err)
	}
}

func TestProvisioningLeaseExpiryRecoversRunningStep(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "lease-expiry")

	first, err := store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "worker-expired", 60*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	step, err := store.ClaimProvisioningStepWithLease(ctx, fixture.taskID, 1, &fixture.host.ID, "install-rke2", first)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	second, err := store.AcquireProvisioningTaskLease(ctx, fixture.taskID, "worker-recovered", 2*time.Second)
	if err != nil || second.Generation != first.Generation+1 {
		t.Fatalf("expired lease was not recovered: first=%+v second=%+v err=%v", first, second, err)
	}
	var status, errorCode string
	if err = pool.QueryRow(ctx, `SELECT status,error_code FROM provisioning_steps WHERE id=$1`, step.ID).Scan(&status, &errorCode); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || errorCode != "PROVISIONING_LEASE_EXPIRED" {
		t.Fatalf("expired running step was not fenced: status=%s code=%s", status, errorCode)
	}
	if _, err = store.RenewProvisioningTaskLease(ctx, fixture.taskID, first, 2*time.Second); !errors.Is(err, platform.ErrProvisioningLeaseLost) {
		t.Fatalf("expired worker renewed its lease: %v", err)
	}
	_ = store.ReleaseProvisioningTaskLease(ctx, fixture.taskID, second)
}

func (e *integrationHostExecutor) Run(context.Context, identity.Principal, string, string, map[string]string) (string, error) {
	result := e.executions[e.calls]
	e.calls++
	return result.output, result.err
}

func TestProvisioningTaskRunnerPersistsRetryAndSanitizedTerminalState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "retry")

	executor := &integrationHostExecutor{executions: []integrationExecution{
		{err: errors.New("remote failed with password=database-password and token=bootstrap-token")},
		{output: "stdout contains database-password and bootstrap-token"},
	}}
	runner := provisioning.TaskRunner{Store: store, Executor: executor}
	steps := []provisioning.Step{{Order: 1, Name: "install-rke2", HostID: &fixture.host.ID, Command: "install-rke2", MaxAttempts: 2}}
	if err := runner.Run(ctx, principal, fixture.taskID, steps); err != nil {
		t.Fatal(err)
	}
	if executor.calls != 2 {
		t.Fatalf("expected one retry, got %d executions", executor.calls)
	}

	var status, logRef, errorCode, errorMessage string
	var attempt int
	if err := pool.QueryRow(ctx, `SELECT status,attempt,COALESCE(sanitized_log_ref,''),COALESCE(error_code,''),COALESCE(error_message,'') FROM provisioning_steps WHERE task_id=$1 AND step_order=1`, fixture.taskID).Scan(&status, &attempt, &logRef, &errorCode, &errorMessage); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" || attempt != 2 || !strings.HasPrefix(logRef, "provisioning://"+fixture.taskID+"/") || errorCode != "" || errorMessage != "" {
		t.Fatalf("unexpected persisted step: status=%s attempt=%d log_ref=%s code=%s message=%s", status, attempt, logRef, errorCode, errorMessage)
	}
	var persisted string
	if err := pool.QueryRow(ctx, `SELECT concat_ws(' ',COALESCE(sanitized_log_ref,''),COALESCE(error_code,''),COALESCE(error_message,'')) FROM provisioning_steps WHERE task_id=$1`, fixture.taskID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"database-password", "bootstrap-token", "stdout contains", "password=", "token="} {
		if strings.Contains(persisted, forbidden) {
			t.Fatalf("provisioning step persisted sensitive output %q: %s", forbidden, persisted)
		}
	}

	var taskStatus, operationStatus string
	if err := pool.QueryRow(ctx, `SELECT pt.status,o.status FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1`, fixture.taskID).Scan(&taskStatus, &operationStatus); err != nil {
		t.Fatal(err)
	}
	if taskStatus != "succeeded" || operationStatus != "succeeded" {
		t.Fatalf("task and operation diverged: task=%s operation=%s", taskStatus, operationStatus)
	}
	var runningEvents, succeededEvents int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='running'),count(*) FILTER (WHERE status='succeeded') FROM operation_events WHERE operation_id=$1`, fixture.operation.ID).Scan(&runningEvents, &succeededEvents); err != nil {
		t.Fatal(err)
	}
	if runningEvents < 2 || succeededEvents != 1 {
		t.Fatalf("unexpected operation event evidence: running=%d succeeded=%d", runningEvents, succeededEvents)
	}

	if err := runner.Run(ctx, principal, fixture.taskID, steps); err != nil {
		t.Fatalf("completed task replay failed: %v", err)
	}
	if executor.calls != 2 {
		t.Fatalf("completed step executed again: %d", executor.calls)
	}
}

func TestProvisioningCancellationWinsSuccessAndBlocksFurtherClaims(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "cancel")

	step, err := store.ClaimProvisioningStep(ctx, fixture.taskID, 1, &fixture.host.ID, "install-rke2")
	if err != nil || step.Attempt != 1 {
		t.Fatalf("initial claim failed: %+v %v", step, err)
	}
	if _, err = store.ClaimProvisioningStep(ctx, fixture.taskID, 1, &fixture.host.ID, "install-rke2"); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("concurrent running step was claimed twice: %v", err)
	}
	cancelledOperation, err := store.CancelOperation(ctx, principal, fixture.operation.ID, testCommand("provisioning-cancel"))
	if err != nil || cancelledOperation.Status != "cancelling" {
		t.Fatalf("running operation cancellation failed: %+v %v", cancelledOperation, err)
	}
	if err = store.CompleteProvisioningStep(ctx, step.ID, "succeeded", "provisioning://"+fixture.taskID+"/completed-after-cancel", "", ""); err != nil {
		t.Fatal(err)
	}
	if err = store.SetProvisioningTaskStatus(ctx, fixture.taskID, "succeeded"); !errors.Is(err, platform.ErrProvisioningCancelled) {
		t.Fatalf("success overwrote cancellation: %v", err)
	}
	if _, err = store.ClaimProvisioningStep(ctx, fixture.taskID, 2, &fixture.host.ID, "join-cluster"); !errors.Is(err, platform.ErrProvisioningCancelled) {
		t.Fatalf("cancelled task accepted another claim: %v", err)
	}

	var taskStatus, operationStatus string
	if err = pool.QueryRow(ctx, `SELECT pt.status,o.status FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1`, fixture.taskID).Scan(&taskStatus, &operationStatus); err != nil {
		t.Fatal(err)
	}
	if taskStatus != "cancelled" || operationStatus != "cancelled" {
		t.Fatalf("cancellation terminal state diverged: task=%s operation=%s", taskStatus, operationStatus)
	}
	var lastStatus string
	if err = pool.QueryRow(ctx, `SELECT status FROM operation_events WHERE operation_id=$1 ORDER BY sequence DESC LIMIT 1`, fixture.operation.ID).Scan(&lastStatus); err != nil {
		t.Fatal(err)
	}
	if lastStatus != "cancelled" {
		t.Fatalf("missing cancelled operation event: %s", lastStatus)
	}
}

func TestProvisioningStoreSanitizesDirectCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	fixture := createProvisioningFixture(t, ctx, pool, store, principal, "sanitize")
	step, err := store.ClaimProvisioningStep(ctx, fixture.taskID, 1, nil, "cluster-plan")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CompleteProvisioningStep(ctx, step.ID, "failed", "provisioning://"+fixture.taskID+"/safe", "REMOTE_ERROR", "-----BEGIN PRIVATE KEY----- password super-secret token bearer-value"); err != nil {
		t.Fatal(err)
	}
	var code, message string
	if err = pool.QueryRow(ctx, `SELECT error_code,error_message FROM provisioning_steps WHERE id=$1`, step.ID).Scan(&code, &message); err != nil {
		t.Fatal(err)
	}
	if code != "PROVISIONING_STEP_FAILED" || message != "provisioning step failed" {
		t.Fatalf("direct completion was not sanitized: code=%s message=%s", code, message)
	}
	second, err := store.ClaimProvisioningStep(ctx, fixture.taskID, 1, nil, "cluster-plan")
	if err != nil || second.ID != step.ID || second.Attempt != 2 {
		t.Fatalf("nil-host retry was not unique and idempotent: %+v %v", second, err)
	}
}

func createProvisioningFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *platform.Store, principal identity.Principal, label string) provisioningFixture {
	t.Helper()
	suffix := label + "-" + uuid.NewString()[:8]
	credential, err := store.CreateCredentialProfile(ctx, principal, "provisioning-"+suffix, "password", "k8s://kupilot-system/"+suffix+"#password", testCommand("provisioning-credential-"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	host, err := store.CreateHost(ctx, principal, platform.Host{Name: "provisioning-" + suffix, Address: suffix + ".example.test", Username: "root", CredentialProfileID: credential.ID, Region: "cn-test"}, testCommand("provisioning-host-"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	cluster, operation, err := store.CreateCluster(ctx, principal, platform.Cluster{Name: "provisioning-" + suffix, Distribution: "rke2", KubernetesVersion: "v1.32.0+rke2r1", Region: "cn-test"}, []string{host.ID}, testCommand("provisioning-cluster-"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	var taskID string
	if err = pool.QueryRow(ctx, `SELECT id FROM provisioning_tasks WHERE cluster_id=$1`, cluster.ID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	// Integration fixtures are driven explicitly by the test process. Keeping
	// them out of the normal queue prevents a concurrently running local/kind
	// Provisioner from stealing their short leases. The queue contract test
	// opts its fixture back into pending immediately before exercising the queue.
	if _, err = pool.Exec(ctx, `UPDATE provisioning_tasks SET status='integration_controlled' WHERE id=$1`, taskID); err != nil {
		t.Fatal(err)
	}
	fixture := provisioningFixture{credential: credential, host: host, cluster: cluster, operation: operation, taskID: taskID}
	t.Cleanup(func() {
		cleanupProvisioningFixture(t, pool, fixture)
		pool.Close()
	})
	return fixture
}

func cleanupProvisioningFixture(t *testing.T, pool *pgxpool.Pool, fixture provisioningFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	queries := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM agent_certificates WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM agent_registration_events WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM agent_bootstrap_sessions WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM agent_registrations WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`, []any{fixture.cluster.ID}},
		{`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`, []any{fixture.cluster.ID}},
		{`DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`, []any{fixture.cluster.ID}},
		{`DELETE FROM agent_registration_tokens WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM provisioning_tasks WHERE id=$1`, []any{fixture.taskID}},
		{`DELETE FROM operation_events WHERE operation_id=$1`, []any{fixture.operation.ID}},
		{`DELETE FROM operations WHERE id=$1`, []any{fixture.operation.ID}},
		{`DELETE FROM audit_events WHERE resource_id IN ($1,$2,$3,$4)`, []any{fixture.credential.ID, fixture.host.ID, fixture.cluster.ID, fixture.operation.ID}},
		{`DELETE FROM outbox_events WHERE aggregate_id IN ($1,$2,$3,$4)`, []any{fixture.credential.ID, fixture.host.ID, fixture.cluster.ID, fixture.operation.ID}},
		{`DELETE FROM idempotency_records WHERE resource_id IN ($1,$2,$3,$4)`, []any{fixture.credential.ID, fixture.host.ID, fixture.cluster.ID, fixture.operation.ID}},
		{`DELETE FROM cluster_hosts WHERE cluster_id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM clusters WHERE id=$1`, []any{fixture.cluster.ID}},
		{`DELETE FROM hosts WHERE id=$1`, []any{fixture.host.ID}},
		{`DELETE FROM credential_profiles WHERE id=$1`, []any{fixture.credential.ID}},
	}
	for _, item := range queries {
		if _, err := pool.Exec(ctx, item.query, item.args...); err != nil {
			t.Errorf("cleanup provisioning fixture: %v (query %s)", err, fmt.Sprintf("%.80s", item.query))
		}
	}
}
