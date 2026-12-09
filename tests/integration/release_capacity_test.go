//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
)

func TestReleaseCapacityReservationIsAtomic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	fakeDNS := providers.NewFakeDNSProvider()
	store := &platform.Store{DB: pool, DNS: fakeDNS, ManagedDomainSuffix: "apps.integration.test"}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	suffix := uuid.NewString()[:8]

	credential, err := store.CreateCredentialProfile(ctx, principal, "capacity-credential-"+suffix, "private_key", "k8s://kupilot-system/capacity-"+suffix+"#key", testCommand("capacity-credential"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := store.CreateHost(ctx, principal, platform.Host{Name: "capacity-host-" + suffix, Address: "capacity-" + suffix + ".example.test", Username: "root", CredentialProfileID: credential.ID, Region: "cn-test"}, testCommand("capacity-host"))
	if err != nil {
		t.Fatal(err)
	}
	cluster, operation, err := store.CreateCluster(ctx, principal, platform.Cluster{Name: "capacity-cluster-" + suffix, Distribution: "rke2", KubernetesVersion: "v1.32.0+rke2r1", Region: "cn-test"}, []string{host.ID}, testCommand("capacity-cluster"))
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
	project, err := store.CreateProject(ctx, principal, "容量测试", "capacity-"+suffix, testCommand("capacity-project"))
	if err != nil {
		t.Fatal(err)
	}
	environment, err := store.CreateEnvironment(ctx, principal, project.ID, "容量测试环境", "test", testCommand("capacity-environment"))
	if err != nil {
		t.Fatal(err)
	}
	application, err := store.CreateApplication(ctx, principal, project.ID, "容量测试应用", "capacity-app-"+suffix, "Deployment", testCommand("capacity-application"))
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := store.CreateArtifact(ctx, principal, platform.Artifact{ApplicationID: application.ID, ImageRepository: "registry.local/capacity", ImageDigest: "sha256:" + strings.Repeat("a", 64)}, testCommand("capacity-artifact"))
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.CreatePlacementTarget(ctx, principal, platform.PlacementTarget{EnvironmentID: environment.ID, ClusterID: cluster.ID, Region: "cn-test", Capabilities: []byte(`{"architecture":"amd64","storage":"rwo"}`), Capacity: platform.ResourceRequest{CPUMillis: 1000, MemoryBytes: 1 << 30, Replicas: 2}}, testCommand("capacity-target"))
	if err != nil {
		t.Fatal(err)
	}
	quota, err := store.UpsertQuotaPolicy(ctx, principal, environment.ID, platform.ResourceRequest{CPUMillis: 1000, MemoryBytes: 1 << 30, Replicas: 2}, 0, testCommand("capacity-quota"))
	if err != nil {
		t.Fatal(err)
	}
	releaseIDs := make([]string, 0, 2)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		cleanupReleaseCapacityFixture(t, cleanupCtx, pool, credential.ID, host.ID, cluster.ID, operation.ID, project.ID, environment.ID, application.ID, artifact.ID, target.ID, quota.ID, releaseIDs)
	})
	if _, err := store.UpsertQuotaPolicy(ctx, principal, environment.ID, quota.Limit, quota.ResourceVersion+1, testCommand("capacity-stale-quota")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("stale quota version was accepted: %v", err)
	}
	eligible, err := store.ListPlacementTargets(ctx, principal, environment.ID, platform.ResourceRequest{CPUMillis: 600, MemoryBytes: 700 << 20, Replicas: 1}, []byte(`{"architecture":"amd64"}`), false)
	if err != nil || len(eligible) != 1 || eligible[0].ClusterID != "" {
		t.Fatalf("tenant placement projection leaked infrastructure or filtered valid target: %+v %v", eligible, err)
	}

	for index := 0; index < 2; index++ {
		desired := []byte(fmt.Sprintf(`{"placement_target_id":%q,"cpu_millis":600,"memory_bytes":%d,"replicas":1,"required_capabilities":{"architecture":"amd64"}}`, target.ID, 700<<20))
		release, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: application.ID, EnvironmentID: environment.ID, ArtifactID: artifact.ID, DesiredSpec: desired}, testCommand(fmt.Sprintf("capacity-release-%d", index)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.TransitionRelease(ctx, principal, release.ID, "submit", testCommand(fmt.Sprintf("capacity-submit-%d", index))); err != nil {
			t.Fatal(err)
		}
		releaseIDs = append(releaseIDs, release.ID)
	}

	var wg sync.WaitGroup
	errorsByRelease := make([]error, len(releaseIDs))
	for index, releaseID := range releaseIDs {
		wg.Add(1)
		go func(index int, releaseID string) {
			defer wg.Done()
			_, errorsByRelease[index] = store.TransitionRelease(ctx, principal, releaseID, "execute", testCommand(fmt.Sprintf("capacity-execute-%d", index)))
		}(index, releaseID)
	}
	wg.Wait()
	succeeded, conflicted := 0, 0
	for _, executeErr := range errorsByRelease {
		switch {
		case executeErr == nil:
			succeeded++
		case errors.Is(executeErr, platform.ErrConflict):
			conflicted++
		default:
			t.Fatalf("unexpected concurrent execution error: %v", executeErr)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("reservation race was not fenced: success=%d conflict=%d errors=%v", succeeded, conflicted, errorsByRelease)
	}
	var reservations, linked, audits, outbox int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM placement_reservations WHERE release_id=ANY($1)`, releaseIDs).Scan(&reservations); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM releases WHERE id=ANY($1) AND status='deploying' AND reservation_id IS NOT NULL`, releaseIDs).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id=ANY($1) AND action='release.execute'`, releaseIDs).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id=ANY($1) AND event_type='release.execute.v1'`, releaseIDs).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if reservations != 1 || linked != 1 || audits != 1 || outbox != 1 {
		t.Fatalf("release/reservation/audit/outbox transaction diverged: reservations=%d linked=%d audits=%d outbox=%d", reservations, linked, audits, outbox)
	}
	if _, err = pool.Exec(ctx, `UPDATE releases SET worker_owner='release-worker-a',worker_lease_expires_at=now()+interval '1 day' WHERE id=ANY($1) AND status='deploying'`, releaseIDs); err != nil {
		t.Fatal(err)
	}
	usage, err := store.GetQuotaPolicy(ctx, principal, environment.ID)
	if err != nil || usage.Used.CPUMillis != 600 || usage.Used.MemoryBytes != 700<<20 || usage.Used.Replicas != 1 {
		t.Fatalf("quota usage is inconsistent: %+v %v", usage, err)
	}
	remaining, err := store.ListPlacementTargets(ctx, principal, environment.ID, platform.ResourceRequest{CPUMillis: 600, MemoryBytes: 700 << 20, Replicas: 1}, nil, false)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("reserved target still advertised impossible capacity: %+v %v", remaining, err)
	}
	connectionID := uuid.NewString()
	if _, err = store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: cluster.ID, AgentID: "release-agent", CertificateSerial: "release-cert", ConnectionID: connectionID, MessageID: uuid.NewString(), ProtocolVersion: "v1", AgentVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	firstLease, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-a", 30*time.Second)
	if err != nil || !found || firstLease.ReleaseID == "" {
		t.Fatalf("release worker did not claim deploying release: %+v found=%v err=%v", firstLease, found, err)
	}
	if _, found, err = store.ClaimNextReleaseWork(ctx, "release-worker-b", 30*time.Second); err != nil || found {
		t.Fatalf("active release lease was claimed concurrently: found=%v err=%v", found, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE releases SET worker_lease_expires_at=now()-interval '1 second' WHERE id=$1`, firstLease.ReleaseID); err != nil {
		t.Fatal(err)
	}
	secondLease, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-b", 30*time.Second)
	if err != nil || !found || secondLease.ReleaseID != firstLease.ReleaseID || secondLease.Lease.Generation <= firstLease.Lease.Generation {
		t.Fatalf("expired release lease was not fenced: first=%+v second=%+v found=%v err=%v", firstLease, secondLease, found, err)
	}
	if _, err = store.EnqueueReleaseApply(ctx, firstLease, time.Minute); !errors.Is(err, platform.ErrReleaseLease) {
		t.Fatalf("stale release worker enqueued a command: %v", err)
	}
	commandID, err := store.EnqueueReleaseApply(ctx, secondLease, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	claimedCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || claimedCommand.ID != commandID || claimedCommand.Type != "apply_release.v1" || claimedCommand.Namespace == "" {
		t.Fatalf("release apply command was not deliverable: %+v found=%v err=%v", claimedCommand, found, err)
	}
	receiptID := uuid.NewString()
	disposition, completedCommand, err := store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: receiptID, Sequence: 1, PayloadKind: "command_receipt"}, CommandID: commandID, Status: "failed", Error: json.RawMessage(`{"code":"APPLY_RELEASE_FAILED"}`)})
	if err != nil || disposition.LastSequence != 1 || completedCommand.Status != "failed" {
		t.Fatalf("release failure receipt was not persisted: disposition=%+v command=%+v err=%v", disposition, completedCommand, err)
	}
	duplicate, _, err := store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: receiptID, Sequence: 1, PayloadKind: "command_receipt"}, CommandID: commandID, Status: "failed", Error: json.RawMessage(`{"code":"APPLY_RELEASE_FAILED"}`)})
	if err != nil || !duplicate.Duplicate {
		t.Fatalf("release receipt replay was not idempotent: %+v %v", duplicate, err)
	}
	var releaseStatus, reservationStatus string
	var releasedAt *time.Time
	if err = pool.QueryRow(ctx, `SELECT r.status,pr.status,pr.released_at FROM releases r JOIN placement_reservations pr ON pr.id=r.reservation_id WHERE r.id=$1`, secondLease.ReleaseID).Scan(&releaseStatus, &reservationStatus, &releasedAt); err != nil {
		t.Fatal(err)
	}
	if releaseStatus != "failed" || reservationStatus != "released" || releasedAt == nil {
		t.Fatalf("failed apply did not compensate reservation: release=%s reservation=%s released=%v", releaseStatus, reservationStatus, releasedAt)
	}
	recovered, err := store.ListPlacementTargets(ctx, principal, environment.ID, platform.ResourceRequest{CPUMillis: 600, MemoryBytes: 700 << 20, Replicas: 1}, nil, false)
	if err != nil || len(recovered) != 1 {
		t.Fatalf("released reservation did not restore capacity: %+v %v", recovered, err)
	}
	desired := []byte(fmt.Sprintf(`{"placement_target_id":%q,"cpu_millis":600,"memory_bytes":%d,"replicas":1,"required_capabilities":{"architecture":"amd64"}}`, target.ID, 700<<20))
	successRelease, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: application.ID, EnvironmentID: environment.ID, ArtifactID: artifact.ID, DesiredSpec: desired}, testCommand("capacity-success-release"))
	if err != nil {
		t.Fatal(err)
	}
	releaseIDs = append(releaseIDs, successRelease.ID)
	if _, err = store.TransitionRelease(ctx, principal, successRelease.ID, "submit", testCommand("capacity-success-submit")); err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRelease(ctx, principal, successRelease.ID, "execute", testCommand("capacity-success-execute")); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE releases SET worker_owner='release-worker-success',worker_lease_expires_at=now()+interval '1 day' WHERE id=$1 AND status='deploying'`, successRelease.ID); err != nil {
		t.Fatal(err)
	}
	successWork, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-success", 30*time.Second)
	if err != nil || !found || successWork.ReleaseID != successRelease.ID {
		t.Fatalf("successful release work was not claimed: %+v found=%v err=%v", successWork, found, err)
	}
	successCommandID, err := store.EnqueueReleaseApply(ctx, successWork, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	successCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || successCommand.ID != successCommandID {
		t.Fatalf("successful release command was not deliverable: %+v found=%v err=%v", successCommand, found, err)
	}
	paused, err := store.PauseRelease(ctx, principal, successRelease.ID, "change window requested", testCommand("capacity-success-pause-deploying"))
	if err != nil || paused.Status != "paused" {
		t.Fatalf("leased release command was not fenced by pause: %+v err=%v", paused, err)
	}
	disposition, lateCommand, err := store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 2, PayloadKind: "command_receipt"}, CommandID: successCommandID, Status: "succeeded", Result: json.RawMessage(`{"applied":true,"late":true}`)})
	if err != nil || disposition.LastSequence != 2 || lateCommand.Status != "cancelled" {
		t.Fatalf("late fenced receipt did not advance sequence safely: disposition=%+v command=%+v err=%v", disposition, lateCommand, err)
	}
	var fencedReleaseStatus, fencedCommandStatus, fencedOperationStatus string
	if err = pool.QueryRow(ctx, `SELECT r.status,c.status,o.status FROM releases r JOIN agent_commands c ON c.id=$2 JOIN operations o ON o.id=c.operation_id WHERE r.id=$1`, successRelease.ID, successCommandID).Scan(&fencedReleaseStatus, &fencedCommandStatus, &fencedOperationStatus); err != nil {
		t.Fatal(err)
	}
	if fencedReleaseStatus != "paused" || fencedCommandStatus != "cancelled" || fencedOperationStatus != "cancelled" {
		t.Fatalf("pause fence diverged: release=%s command=%s operation=%s", fencedReleaseStatus, fencedCommandStatus, fencedOperationStatus)
	}
	resumed, err := store.ResumeRelease(ctx, principal, successRelease.ID, testCommand("capacity-success-resume-deploying"))
	if err != nil || resumed.Status != "deploying" {
		t.Fatalf("paused deployment did not resume into the worker queue: %+v err=%v", resumed, err)
	}
	retryWork, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-resumed", 30*time.Second)
	if err != nil || !found || retryWork.ReleaseID != successRelease.ID {
		t.Fatalf("resumed release was not reclaimable: %+v found=%v err=%v", retryWork, found, err)
	}
	retryCommandID, err := store.EnqueueReleaseApply(ctx, retryWork, time.Minute)
	if err != nil || retryCommandID == successCommandID {
		t.Fatalf("resumed release did not receive a new fenced command: old=%s new=%s err=%v", successCommandID, retryCommandID, err)
	}
	retryCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || retryCommand.ID != retryCommandID {
		t.Fatalf("resumed release command was not deliverable: %+v found=%v err=%v", retryCommand, found, err)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 3, PayloadKind: "command_receipt"}, CommandID: retryCommandID, Status: "succeeded", Result: json.RawMessage(`{"api_version":"apps/v1","kind":"Deployment","name":"safe-name","namespace":"kupilot-private","uid":"private-uid","resource_version":"99","ready_replicas":1,"execution_count":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT r.status,pr.status FROM releases r JOIN placement_reservations pr ON pr.id=r.reservation_id WHERE r.id=$1`, successRelease.ID).Scan(&releaseStatus, &reservationStatus); err != nil {
		t.Fatal(err)
	}
	if releaseStatus != "observing" || reservationStatus != "committed" {
		t.Fatalf("successful apply did not commit reservation: release=%s reservation=%s", releaseStatus, reservationStatus)
	}
	observationNamespace := "kupilot-" + environment.ID[:8]
	observationRows := []struct {
		kind, name, uid, version, summary string
	}{
		{"Deployment", application.Slug, "deployment-observed", "10", fmt.Sprintf(`{"release_id":%q,"application_id":%q,"desired_replicas":1,"ready_replicas":1,"available_replicas":1,"conditions":[{"type":"Available","status":"True","reason":"MinimumReplicasAvailable","message":"must-not-project"}]}`, successRelease.ID, application.ID)},
		{"Pod", application.Slug + "-7b9c", "pod-observed", "11", fmt.Sprintf(`{"release_id":%q,"application_id":%q,"phase":"Running","pod_ip":"10.244.0.99","containers":[{"name":"application","ready":true,"restart_count":2,"state":{"status":"running"},"image_id":"must-not-project"}]}`, successRelease.ID, application.ID)},
		{"Pod", "other-release-pod", "other-pod", "12", fmt.Sprintf(`{"release_id":%q,"phase":"Running","containers":[{"name":"application","ready":true,"restart_count":0}]}`, uuid.NewString())},
		{"Event", "release-warning", "event-observed", "13", fmt.Sprintf(`{"type":"Warning","reason":"BackOff","action":"Retry","count":3,"message":"free-form must-not-project","regarding":{"api_version":"v1","kind":"Pod","namespace":%q,"name":%q,"uid":"pod-observed"}}`, observationNamespace, application.Slug+"-7b9c")},
	}
	for _, row := range observationRows {
		if _, err = pool.Exec(ctx, `INSERT INTO cluster_resource_summaries(cluster_id,api_version,kind,namespace,name,uid,resource_version,summary) VALUES($1,CASE WHEN $2 IN ('Deployment','StatefulSet') THEN 'apps/v1' ELSE 'v1' END,$2,$3,$4,$5,$6,$7)`, cluster.ID, row.kind, observationNamespace, row.name, row.uid, row.version, row.summary); err != nil {
			t.Fatal(err)
		}
	}
	observation, err := store.GetReleaseObservation(ctx, principal, successRelease.ID)
	if err != nil {
		t.Fatal(err)
	}
	encodedObservation, _ := json.Marshal(observation)
	if observation.Workload == nil || len(observation.Pods) != 1 || len(observation.Events) != 1 || observation.Metrics.DesiredReplicas != 1 || observation.Metrics.ReadyReplicas != 1 || observation.Metrics.PodCount != 1 || observation.Metrics.ReadyPods != 1 || observation.Metrics.ContainerRestarts != 2 {
		t.Fatalf("release observation projection is incomplete: %+v", observation)
	}
	for _, forbidden := range []string{cluster.ID, observationNamespace, "10.244.0.99", "free-form must-not-project", "must-not-project", "image_id", "pod_ip", "other-release-pod"} {
		if strings.Contains(string(encodedObservation), forbidden) {
			t.Fatalf("release observation leaked forbidden field %q: %s", forbidden, encodedObservation)
		}
	}
	if _, err = store.GetReleaseObservation(ctx, identity.Principal{UserID: principal.UserID, TenantID: uuid.NewString()}, successRelease.ID); err == nil {
		t.Fatalf("cross-tenant release observation was not denied: %v", err)
	}
	paused, err = store.PauseRelease(ctx, principal, successRelease.ID, "hold before final observation", testCommand("capacity-success-pause-observing"))
	if err != nil || paused.Status != "paused" {
		t.Fatalf("observing release could not be paused: %+v err=%v", paused, err)
	}
	resumed, err = store.ResumeRelease(ctx, principal, successRelease.ID, testCommand("capacity-success-resume-observing"))
	if err != nil || resumed.Status != "observing" {
		t.Fatalf("observing release did not resume to observation: %+v err=%v", resumed, err)
	}
	completeCommand := testCommand("capacity-success-complete")
	report, err := store.CompleteRelease(ctx, principal, successRelease.ID, completeCommand)
	if err != nil || report.Result != "succeeded" || report.Checksum == "" || !report.ChecksumValid {
		t.Fatalf("ready observation did not generate an immutable report: %+v err=%v", report, err)
	}
	replayedReport, err := store.CompleteRelease(ctx, principal, successRelease.ID, completeCommand)
	if err != nil || replayedReport.ID != report.ID || replayedReport.Checksum != report.Checksum {
		t.Fatalf("report completion was not idempotent: first=%+v replay=%+v err=%v", report, replayedReport, err)
	}
	storedReport, err := store.GetReleaseReport(ctx, principal, successRelease.ID)
	if err != nil || storedReport.ID != report.ID || !storedReport.ChecksumValid {
		t.Fatalf("stored report checksum did not verify: %+v err=%v", storedReport, err)
	}
	encodedReport, _ := json.Marshal(storedReport)
	for _, forbidden := range []string{cluster.ID, observationNamespace, "10.244.0.99", "free-form must-not-project", "kupilot-private", "private-uid", "resource_version"} {
		if strings.Contains(string(encodedReport), forbidden) {
			t.Fatalf("release report leaked physical field %q: %s", forbidden, encodedReport)
		}
	}
	if _, err = store.GetReleaseReport(ctx, identity.Principal{UserID: principal.UserID, TenantID: uuid.NewString()}, successRelease.ID); err == nil {
		t.Fatalf("cross-tenant report was not hidden: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE release_reports SET result='failed' WHERE id=$1`, report.ID); err == nil || !strings.Contains(err.Error(), "release reports are immutable") {
		t.Fatalf("database allowed immutable release report update: %v", err)
	}
	logCommand := testCommand("capacity-release-logs")
	logSubmission, err := store.CreateReleaseLogRequest(ctx, principal, successRelease.ID, platform.ReleaseLogRequest{PodName: application.Slug + "-7b9c", TailLines: 50, SinceSeconds: 600}, logCommand)
	if err != nil {
		t.Fatal(err)
	}
	replayedLogSubmission, err := store.CreateReleaseLogRequest(ctx, principal, successRelease.ID, platform.ReleaseLogRequest{PodName: application.Slug + "-7b9c", TailLines: 50, SinceSeconds: 600}, logCommand)
	if err != nil || replayedLogSubmission.ID != logSubmission.ID {
		t.Fatalf("release log request was not idempotent: first=%+v replay=%+v err=%v", logSubmission, replayedLogSubmission, err)
	}
	encodedSubmission, _ := json.Marshal(logSubmission)
	if strings.Contains(string(encodedSubmission), cluster.ID) || strings.Contains(string(encodedSubmission), observationNamespace) {
		t.Fatalf("release log submission leaked infrastructure: %s", encodedSubmission)
	}
	logAgentCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || logAgentCommand.ID != logSubmission.ID || logAgentCommand.Type != "get_release_logs.v1" || logAgentCommand.Namespace != observationNamespace {
		t.Fatalf("release log command was not routed internally: command=%+v found=%v err=%v", logAgentCommand, found, err)
	}
	logResult := json.RawMessage(fmt.Sprintf(`{"pod_name":%q,"container":"application","logs":"service ready","lines":1,"truncated":false,"collected_at":"2026-07-22T00:00:00Z","execution_count":1}`, application.Slug+"-7b9c"))
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 4, PayloadKind: "command_receipt"}, CommandID: logSubmission.ID, Status: "succeeded", Result: logResult}); err != nil {
		t.Fatal(err)
	}
	logView, err := store.GetReleaseLogRequest(ctx, principal, successRelease.ID, logSubmission.ID)
	if err != nil || logView.Status != "succeeded" || logView.Logs != "service ready" || logView.PodName != application.Slug+"-7b9c" || logView.Container != "application" {
		t.Fatalf("release log result projection is incomplete: %+v err=%v", logView, err)
	}
	encodedLogView, _ := json.Marshal(logView)
	if strings.Contains(string(encodedLogView), cluster.ID) || strings.Contains(string(encodedLogView), observationNamespace) {
		t.Fatalf("release log result leaked infrastructure: %s", encodedLogView)
	}
	exposure, domain, err := store.CreateExposure(ctx, principal, platform.Exposure{ApplicationID: application.ID, EnvironmentID: environment.ID, Type: "public", Protocol: "https", ServicePort: 8080}, "capacity-"+suffix+".apps.example.test", testCommand("capacity-exposure"))
	if err != nil {
		t.Fatal(err)
	}
	if domain.DomainType != "custom" || domain.OwnershipStatus != "pending" || domain.VerificationName != "_kubepilot-challenge."+domain.FQDN || !strings.HasPrefix(domain.VerificationValue, "kubepilot-verification=") {
		t.Fatalf("custom domain did not return a bounded TXT challenge: %+v", domain)
	}
	if _, err = store.PublishExposure(ctx, principal, exposure.ID, testCommand("capacity-exposure-unverified-publish")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("unverified custom domain was publishable: %v", err)
	}
	if err = fakeDNS.Upsert(ctx, providers.DNSRecord{Name: domain.VerificationName, Type: "TXT", Value: "wrong-value", TTL: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.VerifyDomainOwnership(ctx, principal, exposure.ID, testCommand("capacity-exposure-wrong-verify")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("wrong TXT value verified custom-domain ownership: %v", err)
	}
	if err = fakeDNS.Upsert(ctx, providers.DNSRecord{Name: domain.VerificationName, Type: "TXT", Value: domain.VerificationValue, TTL: 60}); err != nil {
		t.Fatal(err)
	}
	verifiedDomain, err := store.VerifyDomainOwnership(ctx, principal, exposure.ID, testCommand("capacity-exposure-verify"))
	if err != nil || verifiedDomain.OwnershipStatus != "verified" || verifiedDomain.VerifiedAt == nil {
		t.Fatalf("custom domain ownership did not verify: %+v err=%v", verifiedDomain, err)
	}
	managedExposure, managedDomain, err := store.CreateExposure(ctx, principal, platform.Exposure{ApplicationID: application.ID, EnvironmentID: environment.ID, Type: "public", Protocol: "https", ServicePort: 8081}, "", testCommand("capacity-managed-exposure"))
	if err != nil || managedDomain.DomainType != "managed" || managedDomain.OwnershipStatus != "verified" || !strings.HasSuffix(managedDomain.FQDN, ".apps.integration.test") || managedDomain.VerificationName != "" {
		t.Fatalf("managed domain was not automatically allocated and verified: exposure=%+v domain=%+v err=%v", managedExposure, managedDomain, err)
	}
	exposureSubmission, err := store.PublishExposure(ctx, principal, exposure.ID, testCommand("capacity-exposure-publish"))
	if err != nil || exposureSubmission.Operation.Status != "pending" || exposureSubmission.Exposure.Status != "provisioning" || exposureSubmission.Domain.GatewayStatus != "provisioning" {
		t.Fatalf("exposure publish was not queued: %+v err=%v", exposureSubmission, err)
	}
	exposureCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || exposureCommand.Type != "apply_exposure.v1" || exposureCommand.Namespace != observationNamespace {
		t.Fatalf("exposure Agent command was not namespace routed: %+v found=%v err=%v", exposureCommand, found, err)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 5, PayloadKind: "command_receipt"}, CommandID: exposureCommand.ID, Status: "succeeded", Result: json.RawMessage(`{"service_applied":true,"route_applied":true,"certificate_applied":true,"gateway_status":"pending","gateway_reason":"AwaitingProgrammed","backend_status":"pending","backend_reason":"AwaitingResolvedRefs","tls_status":"pending","tls_reason":"AwaitingReady"}`)}); err != nil {
		t.Fatal(err)
	}
	pendingExposure, err := store.GetExposureStatus(ctx, principal, exposure.ID)
	if err != nil || pendingExposure.Exposure.Status != "reconciling" || pendingExposure.Domain.GatewayStatus != "pending" || pendingExposure.Domain.BackendStatus != "pending" || pendingExposure.Domain.TLSStatus != "pending" {
		t.Fatalf("pending controller conditions were not kept independent: %+v err=%v", pendingExposure, err)
	}
	reconcileSubmission, err := store.PublishExposure(ctx, principal, exposure.ID, testCommand("capacity-exposure-reconcile"))
	if err != nil || reconcileSubmission.Exposure.Status != "provisioning" || reconcileSubmission.Operation.Status != "pending" {
		t.Fatalf("exposure condition reconciliation was not submitted: %+v err=%v", reconcileSubmission, err)
	}
	reconcileCommand, found, err := store.ClaimAgentCommand(ctx, cluster.ID, "release-agent")
	if err != nil || !found || reconcileCommand.Type != "apply_exposure.v1" || reconcileCommand.ID == exposureCommand.ID {
		t.Fatalf("exposure condition reconciliation was not requeued: %+v found=%v err=%v", reconcileCommand, found, err)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: cluster.ID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 6, PayloadKind: "command_receipt"}, CommandID: reconcileCommand.ID, Status: "succeeded", Result: json.RawMessage(`{"service_applied":true,"route_applied":true,"certificate_applied":true,"gateway_status":"ready","gateway_reason":"Programmed","backend_status":"ready","backend_reason":"ResolvedRefs","tls_status":"ready","tls_reason":"Ready","namespace":"must-not-project"}`)}); err != nil {
		t.Fatal(err)
	}
	exposureStatus, err := store.GetExposureStatus(ctx, principal, exposure.ID)
	if err != nil || exposureStatus.Exposure.Status != "gateway_ready" || exposureStatus.Domain.GatewayStatus != "ready" || exposureStatus.Domain.BackendStatus != "ready" || exposureStatus.Domain.DNSStatus != "pending" || exposureStatus.Domain.TLSStatus != "ready" || exposureStatus.Domain.CertificateName == "" || exposureStatus.Domain.LastReconciledAt == nil || exposureStatus.Domain.ID != domain.ID {
		t.Fatalf("exposure status dimensions diverged: %+v err=%v", exposureStatus, err)
	}
	encodedExposure, _ := json.Marshal(exposureStatus)
	for _, forbidden := range []string{cluster.ID, observationNamespace, "must-not-project", "agent_id"} {
		if strings.Contains(string(encodedExposure), forbidden) {
			t.Fatalf("tenant exposure status leaked physical field %q: %s", forbidden, encodedExposure)
		}
	}
	dnsWork, found, err := store.ClaimNextExposureDNS(ctx, "dns-worker-a", 30*time.Second)
	if err != nil || !found || dnsWork.ExposureID != exposure.ID {
		t.Fatalf("DNS work was not claimed: %+v found=%v err=%v", dnsWork, found, err)
	}
	if _, duplicateFound, duplicateErr := store.ClaimNextExposureDNS(ctx, "dns-worker-b", 30*time.Second); duplicateErr != nil || duplicateFound {
		t.Fatalf("leased DNS work was claimed twice: found=%v err=%v", duplicateFound, duplicateErr)
	}
	if err = store.ReconcileExposureDNSWork(ctx, dnsWork, fakeDNS, "shared-gateway.apps.example.test"); err != nil {
		t.Fatal(err)
	}
	dnsStatus, err := store.GetExposureStatus(ctx, principal, exposure.ID)
	if err != nil || dnsStatus.Exposure.Status != "active" || dnsStatus.Domain.Status != "active" || dnsStatus.Domain.DNSStatus != "ready" || dnsStatus.Domain.TLSStatus != "ready" {
		t.Fatalf("FakeDNS reconciliation did not preserve independent TLS state: %+v err=%v", dnsStatus, err)
	}
	records, err := fakeDNS.Lookup(ctx, domain.FQDN, "CNAME")
	if err != nil || len(records) != 1 || records[0].Value != "shared-gateway.apps.example.test" || records[0].TTL != 60 {
		t.Fatalf("FakeDNS provider contract diverged: %+v err=%v", records, err)
	}
	releaseIDs = append(releaseIDs, exerciseExecutableRollback(t, ctx, pool, store, principal, cluster.ID, connectionID, application, environment, artifact, target, successRelease, report)...)
}

func exerciseExecutableRollback(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *platform.Store, principal identity.Principal, clusterID, connectionID string, application platform.Application, environment platform.Environment, artifact platform.Artifact, target platform.PlacementTarget, successful platform.Release, successfulReport platform.ReleaseReport) []string {
	t.Helper()
	desired := []byte(fmt.Sprintf(`{"placement_target_id":%q,"cpu_millis":300,"memory_bytes":%d,"replicas":1,"required_capabilities":{"architecture":"amd64"}}`, target.ID, 256<<20))
	current, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: application.ID, EnvironmentID: environment.ID, ArtifactID: artifact.ID, DesiredSpec: desired}, testCommand("capacity-rollback-current"))
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{current.ID}
	if _, err = store.TransitionRelease(ctx, principal, current.ID, "submit", testCommand("capacity-rollback-current-submit")); err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionRelease(ctx, principal, current.ID, "execute", testCommand("capacity-rollback-current-execute")); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE releases SET worker_owner='release-worker-rollback-current',worker_lease_expires_at=now()+interval '1 day' WHERE id=$1`, current.ID); err != nil {
		t.Fatal(err)
	}
	currentWork, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-rollback-current", 30*time.Second)
	if err != nil || !found || currentWork.ReleaseID != current.ID {
		t.Fatalf("current release work was not claimed: %+v found=%v err=%v", currentWork, found, err)
	}
	currentCommandID, err := store.EnqueueReleaseApply(ctx, currentWork, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if command, found, claimErr := store.ClaimAgentCommand(ctx, clusterID, "release-agent"); claimErr != nil || !found || command.ID != currentCommandID {
		t.Fatalf("current release command was not claimed: %+v found=%v err=%v", command, found, claimErr)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 7, PayloadKind: "command_receipt"}, CommandID: currentCommandID, Status: "succeeded", Result: json.RawMessage(`{"api_version":"apps/v1","kind":"Deployment","name":"current","ready_replicas":1,"execution_count":1}`)}); err != nil {
		t.Fatal(err)
	}
	var oldReservationStatus, currentReservationStatus string
	if err = pool.QueryRow(ctx, `SELECT old.status,current.status FROM releases old_release JOIN placement_reservations old ON old.id=old_release.reservation_id JOIN releases current_release ON current_release.id=$2 JOIN placement_reservations current ON current.id=current_release.reservation_id WHERE old_release.id=$1`, successful.ID, current.ID).Scan(&oldReservationStatus, &currentReservationStatus); err != nil {
		t.Fatal(err)
	}
	if oldReservationStatus != "released" || currentReservationStatus != "committed" {
		t.Fatalf("successful replacement did not transfer active capacity: old=%s current=%s", oldReservationStatus, currentReservationStatus)
	}

	failedRollback, err := store.TransitionRelease(ctx, principal, current.ID, "rollback", testCommand("capacity-rollback-first"))
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, failedRollback.ID)
	if failedRollback.Status != "deploying" || failedRollback.RollbackOfReleaseID == nil || *failedRollback.RollbackOfReleaseID != current.ID || failedRollback.RollbackTargetID == nil || *failedRollback.RollbackTargetID != successful.ID || failedRollback.ArtifactID != successful.ArtifactID {
		t.Fatalf("rollback did not bind source and prior successful target: %+v", failedRollback)
	}
	var rollbackSpec struct {
		CPUMillis int64 `json:"cpu_millis"`
	}
	if json.Unmarshal(failedRollback.DesiredSpec, &rollbackSpec) != nil || rollbackSpec.CPUMillis != 600 {
		t.Fatalf("rollback did not copy target desired spec: %s", failedRollback.DesiredSpec)
	}
	failedWork, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-rollback-failed", 30*time.Second)
	if err != nil || !found || failedWork.ReleaseID != failedRollback.ID {
		t.Fatalf("failed rollback work was not claimed: %+v found=%v err=%v", failedWork, found, err)
	}
	failedCommandID, err := store.EnqueueReleaseApply(ctx, failedWork, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if command, found, claimErr := store.ClaimAgentCommand(ctx, clusterID, "release-agent"); claimErr != nil || !found || command.ID != failedCommandID {
		t.Fatalf("failed rollback command was not claimed: %+v found=%v err=%v", command, found, claimErr)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 8, PayloadKind: "command_receipt"}, CommandID: failedCommandID, Status: "failed", Error: json.RawMessage(`{"code":"ROLLBACK_APPLY_FAILED"}`)}); err != nil {
		t.Fatal(err)
	}
	var restoredSourceStatus, restoredReservationStatus, failedRollbackStatus string
	if err = pool.QueryRow(ctx, `SELECT source.status,source_reservation.status,rollback.status FROM releases source JOIN placement_reservations source_reservation ON source_reservation.id=source.reservation_id JOIN releases rollback ON rollback.id=$2 WHERE source.id=$1`, current.ID, failedRollback.ID).Scan(&restoredSourceStatus, &restoredReservationStatus, &failedRollbackStatus); err != nil {
		t.Fatal(err)
	}
	if restoredSourceStatus != "observing" || restoredReservationStatus != "committed" || failedRollbackStatus != "failed" {
		t.Fatalf("failed rollback did not restore the previous active allocation: source=%s reservation=%s rollback=%s", restoredSourceStatus, restoredReservationStatus, failedRollbackStatus)
	}

	retryRollback, err := store.TransitionRelease(ctx, principal, failedRollback.ID, "rollback", testCommand("capacity-rollback-retry"))
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, retryRollback.ID)
	retryWork, found, err := store.ClaimNextReleaseWork(ctx, "release-worker-rollback-retry", 30*time.Second)
	if err != nil || !found || retryWork.ReleaseID != retryRollback.ID {
		t.Fatalf("retry rollback work was not claimed: %+v found=%v err=%v", retryWork, found, err)
	}
	retryCommandID, err := store.EnqueueReleaseApply(ctx, retryWork, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if command, found, claimErr := store.ClaimAgentCommand(ctx, clusterID, "release-agent"); claimErr != nil || !found || command.ID != retryCommandID {
		t.Fatalf("retry rollback command was not claimed: %+v found=%v err=%v", command, found, claimErr)
	}
	if _, _, err = store.RecordAgentCommandReceipt(ctx, platform.AgentCommandReceiptInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: "release-agent", ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 9, PayloadKind: "command_receipt"}, CommandID: retryCommandID, Status: "succeeded", Result: json.RawMessage(`{"api_version":"apps/v1","kind":"Deployment","name":"rollback","ready_replicas":1,"execution_count":1}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE cluster_resource_summaries SET summary=jsonb_set(summary,'{release_id}',to_jsonb($2::text),true),resource_version=(resource_version::bigint+10)::text,last_seen_at=now() WHERE cluster_id=$1 AND kind IN ('Deployment','Pod') AND deleted=false`, clusterID, retryRollback.ID); err != nil {
		t.Fatal(err)
	}
	rollbackReport, err := store.CompleteRelease(ctx, principal, retryRollback.ID, testCommand("capacity-rollback-complete"))
	if err != nil || !rollbackReport.ChecksumValid {
		t.Fatalf("retry rollback did not complete with a report: %+v err=%v", rollbackReport, err)
	}
	var stages map[string]any
	if json.Unmarshal(rollbackReport.StageResults, &stages) != nil {
		t.Fatalf("decode rollback report stages: %s", rollbackReport.StageResults)
	}
	rollbackStage, _ := stages["rollback"].(map[string]any)
	if rollbackStage["rollback_target_release_id"] != successful.ID || rollbackStage["target_report_checksum"] != successfulReport.Checksum {
		t.Fatalf("rollback report is not bound to immutable target evidence: %s", rollbackReport.StageResults)
	}
	var currentStatus, failedStatus, retryStatus, activeReservationStatus string
	if err = pool.QueryRow(ctx, `SELECT current.status,failed.status,retry.status,reservation.status FROM releases current JOIN releases failed ON failed.id=$2 JOIN releases retry ON retry.id=$3 JOIN placement_reservations reservation ON reservation.id=retry.reservation_id WHERE current.id=$1`, current.ID, failedRollback.ID, retryRollback.ID).Scan(&currentStatus, &failedStatus, &retryStatus, &activeReservationStatus); err != nil {
		t.Fatal(err)
	}
	if currentStatus != "rolled_back" || failedStatus != "rolled_back" || retryStatus != "succeeded" || activeReservationStatus != "committed" {
		t.Fatalf("successful retry did not close rollback chain: current=%s failed=%s retry=%s reservation=%s", currentStatus, failedStatus, retryStatus, activeReservationStatus)
	}
	unchangedReport, err := store.GetReleaseReport(ctx, principal, successful.ID)
	if err != nil || unchangedReport.ID != successfulReport.ID || unchangedReport.Checksum != successfulReport.Checksum || !unchangedReport.ChecksumValid {
		t.Fatalf("rollback mutated target history: before=%+v after=%+v err=%v", successfulReport, unchangedReport, err)
	}
	return ids
}

func cleanupReleaseCapacityFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, credentialID, hostID, clusterID, operationID, projectID, environmentID, applicationID, artifactID, targetID, quotaID string, releaseIDs []string) {
	t.Helper()
	queries := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM audit_events WHERE resource_id=ANY($1) OR resource_id IN ($2,$3) OR resource_id IN (SELECT id FROM releases WHERE application_id=$4)`, []any{releaseIDs, targetID, quotaID, applicationID}},
		{`DELETE FROM outbox_events WHERE aggregate_id=ANY($1) OR aggregate_id IN ($2,$3) OR aggregate_id IN (SELECT id FROM releases WHERE application_id=$4)`, []any{releaseIDs, targetID, quotaID, applicationID}},
		{`UPDATE releases SET reservation_id=NULL,command_id=NULL,rollback_replaced_reservation_id=NULL WHERE application_id=$1`, []any{applicationID}},
		{`UPDATE exposures SET command_id=NULL,operation_id=NULL WHERE application_id=$1`, []any{applicationID}},
		{`DELETE FROM agent_command_receipts WHERE command_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`, []any{clusterID}},
		{`DELETE FROM operation_events WHERE operation_id IN (SELECT operation_id FROM agent_commands WHERE cluster_id=$1)`, []any{clusterID}},
		{`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`, []any{clusterID}},
		{`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`, []any{clusterID}},
		{`WITH deleted AS (DELETE FROM agent_commands WHERE cluster_id=$1 RETURNING operation_id) DELETE FROM operations WHERE id IN (SELECT operation_id FROM deleted)`, []any{clusterID}},
		{`DELETE FROM agent_inbound_messages WHERE cluster_id=$1`, []any{clusterID}},
		{`DELETE FROM agent_registrations WHERE cluster_id=$1`, []any{clusterID}},
		{`DELETE FROM cluster_resource_summaries WHERE cluster_id=$1`, []any{clusterID}},
		{`DELETE FROM placement_reservations WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, []any{applicationID}},
		{`DELETE FROM release_reports WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, []any{applicationID}},
		{`DELETE FROM release_snapshots WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, []any{applicationID}},
		{`DELETE FROM releases WHERE application_id=$1`, []any{applicationID}},
		{`DELETE FROM certificates WHERE domain_binding_id IN (SELECT id FROM domain_bindings WHERE exposure_id IN (SELECT id FROM exposures WHERE application_id=$1))`, []any{applicationID}},
		{`DELETE FROM domain_bindings WHERE exposure_id IN (SELECT id FROM exposures WHERE application_id=$1)`, []any{applicationID}},
		{`DELETE FROM exposures WHERE application_id=$1`, []any{applicationID}},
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
		{`DELETE FROM idempotency_records WHERE idempotency_key LIKE 'integration-capacity-%'`, nil},
	}
	for _, item := range queries {
		if _, err := pool.Exec(ctx, item.query, item.args...); err != nil {
			t.Errorf("cleanup release capacity fixture: %v", err)
		}
	}
}
