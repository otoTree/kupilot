package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

// ReleaseReport is an immutable, tenant-safe account of the facts used to
// declare a release successful. Physical cluster and namespace identifiers are
// deliberately excluded from the persisted report body and API projection.
type ReleaseReport struct {
	ID            string          `json:"id"`
	ReleaseID     string          `json:"release_id"`
	Result        string          `json:"result"`
	StageResults  json.RawMessage `json:"stage_results"`
	MetricsDelta  json.RawMessage `json:"metrics_delta"`
	Checksum      string          `json:"checksum"`
	ChecksumValid bool            `json:"checksum_valid"`
	GeneratedAt   time.Time       `json:"generated_at"`
}

func (s *Store) PauseRelease(ctx context.Context, principal identity.Principal, releaseID, reason string, cmd Command) (Release, error) {
	if err := s.requireAllowed(ctx, principal, "release", "pause"); err != nil {
		return Release{}, err
	}
	if validateID(releaseID) != nil || len(reason) > 2000 {
		return Release{}, fmt.Errorf("%w: invalid release pause", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Release{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "release.pause:"+releaseID, cmd)
	if err != nil {
		return Release{}, err
	}
	if replay != nil {
		var release Release
		return release, json.Unmarshal(replay, &release)
	}
	var previous string
	var commandID *string
	if err = tx.QueryRow(ctx, `SELECT status,command_id FROM releases WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, releaseID, principal.TenantID).Scan(&previous, &commandID); errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	} else if err != nil {
		return Release{}, err
	}
	if previous != "deploying" && previous != "observing" {
		return Release{}, fmt.Errorf("%w: only a deploying or observing release can be paused", ErrConflict)
	}
	if previous == "deploying" && commandID != nil {
		var operationID *string
		if err = tx.QueryRow(ctx, `UPDATE agent_commands SET status='cancelled',completed_at=now(),lease_until=NULL,updated_at=now(),resource_version=resource_version+1
			WHERE id=$1 AND status IN ('queued','leased') RETURNING operation_id`, *commandID).Scan(&operationID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Release{}, err
		}
		if operationID != nil {
			if _, err = tx.Exec(ctx, `UPDATE operations SET status='cancelled',progress=100,error='{"code":"RELEASE_PAUSED"}'::jsonb,updated_at=now() WHERE id=$1 AND status IN ('pending','running')`, *operationID); err != nil {
				return Release{}, err
			}
			var sequence int64
			if err = tx.QueryRow(ctx, `SELECT COALESCE(max(sequence),0)+1 FROM operation_events WHERE operation_id=$1`, *operationID).Scan(&sequence); err != nil {
				return Release{}, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,$2,'cancelled',100,'Release execution paused')`, *operationID, sequence); err != nil {
				return Release{}, err
			}
		}
	}
	var release Release
	err = tx.QueryRow(ctx, `UPDATE releases SET status='paused',paused_from_status=$1,paused_at=now(),
		command_id=CASE WHEN $1='deploying' THEN NULL ELSE command_id END,
		worker_owner=NULL,worker_lease_expires_at=NULL,worker_lease_generation=worker_lease_generation+1,
		updated_at=now(),resource_version=resource_version+1
		WHERE id=$2 AND tenant_id=$3
		RETURNING id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,rollback_of_release_id,desired_spec,resource_version,created_at,updated_at`, previous, releaseID, principal.TenantID).
		Scan(&release.ID, &release.ApplicationID, &release.EnvironmentID, &release.ArtifactID, &release.Revision, &release.Strategy, &release.Status, &release.RequestedBy, &release.ReservationID, &release.RollbackOfReleaseID, &release.DesiredSpec, &release.ResourceVersion, &release.CreatedAt, &release.UpdatedAt)
	if err != nil {
		return Release{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.pause", "release", releaseID, cmd, map[string]any{"paused_from_status": previous, "reason": reason, "execution_fenced": previous == "deploying"}); err != nil {
		return Release{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "release.pause:"+releaseID, cmd, 200, releaseID, release); err != nil {
		return Release{}, err
	}
	return release, tx.Commit(ctx)
}

func (s *Store) ResumeRelease(ctx context.Context, principal identity.Principal, releaseID string, cmd Command) (Release, error) {
	if err := s.requireAllowed(ctx, principal, "release", "resume"); err != nil {
		return Release{}, err
	}
	if validateID(releaseID) != nil {
		return Release{}, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Release{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "release.resume:"+releaseID, cmd)
	if err != nil {
		return Release{}, err
	}
	if replay != nil {
		var release Release
		return release, json.Unmarshal(replay, &release)
	}
	var previous string
	var reservationID *string
	if err = tx.QueryRow(ctx, `SELECT paused_from_status,reservation_id FROM releases WHERE id=$1 AND tenant_id=$2 AND status='paused' FOR UPDATE`, releaseID, principal.TenantID).Scan(&previous, &reservationID); errors.Is(err, pgx.ErrNoRows) {
		return Release{}, fmt.Errorf("%w: release is not paused", ErrConflict)
	} else if err != nil {
		return Release{}, err
	}
	if previous != "deploying" && previous != "observing" {
		return Release{}, fmt.Errorf("%w: invalid paused release state", ErrConflict)
	}
	if previous == "deploying" {
		if reservationID == nil {
			return Release{}, fmt.Errorf("%w: paused deployment has no reservation", ErrConflict)
		}
		result, updateErr := tx.Exec(ctx, `UPDATE placement_reservations SET expires_at=GREATEST(expires_at,now()+interval '15 minutes') WHERE id=$1 AND status='reserved'`, *reservationID)
		if updateErr != nil {
			return Release{}, updateErr
		}
		if result.RowsAffected() != 1 {
			return Release{}, fmt.Errorf("%w: paused deployment reservation is no longer active", ErrConflict)
		}
	}
	var release Release
	err = tx.QueryRow(ctx, `UPDATE releases SET status=$1,paused_from_status=NULL,paused_at=NULL,updated_at=now(),resource_version=resource_version+1
		WHERE id=$2 AND tenant_id=$3 AND status='paused'
		RETURNING id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,rollback_of_release_id,desired_spec,resource_version,created_at,updated_at`, previous, releaseID, principal.TenantID).
		Scan(&release.ID, &release.ApplicationID, &release.EnvironmentID, &release.ArtifactID, &release.Revision, &release.Strategy, &release.Status, &release.RequestedBy, &release.ReservationID, &release.RollbackOfReleaseID, &release.DesiredSpec, &release.ResourceVersion, &release.CreatedAt, &release.UpdatedAt)
	if err != nil {
		return Release{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.resume", "release", releaseID, cmd, map[string]any{"resumed_to_status": previous}); err != nil {
		return Release{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "release.resume:"+releaseID, cmd, 200, releaseID, release); err != nil {
		return Release{}, err
	}
	return release, tx.Commit(ctx)
}

func (s *Store) CompleteRelease(ctx context.Context, principal identity.Principal, releaseID string, cmd Command) (ReleaseReport, error) {
	if err := s.requireAllowed(ctx, principal, "release", "complete"); err != nil {
		return ReleaseReport{}, err
	}
	if validateID(releaseID) != nil {
		return ReleaseReport{}, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ReleaseReport{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "release.complete:"+releaseID, cmd)
	if err != nil {
		return ReleaseReport{}, err
	}
	if replay != nil {
		var report ReleaseReport
		return report, json.Unmarshal(replay, &report)
	}
	var status, environmentID, applicationName, workloadKind, snapshotChecksum, governanceChecksum, environmentType string
	var clusterID *string
	var commandID, reservationID, rollbackOfID, rollbackTargetID *string
	err = tx.QueryRow(ctx, `SELECT r.status,r.environment_id,a.slug,a.workload_kind,rs.checksum,r.governance_checksum,e.type,
		pt.cluster_id,r.command_id,r.reservation_id,r.rollback_of_release_id,r.rollback_target_release_id
		FROM releases r JOIN applications a ON a.id=r.application_id JOIN environments e ON e.id=r.environment_id
		JOIN release_snapshots rs ON rs.release_id=r.id
		LEFT JOIN placement_reservations pr ON pr.id=r.reservation_id LEFT JOIN placement_targets pt ON pt.id=pr.target_id
		WHERE r.id=$1 AND r.tenant_id=$2 FOR UPDATE OF r`, releaseID, principal.TenantID).
		Scan(&status, &environmentID, &applicationName, &workloadKind, &snapshotChecksum, &governanceChecksum, &environmentType, &clusterID, &commandID, &reservationID, &rollbackOfID, &rollbackTargetID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseReport{}, ErrNotFound
	}
	if err != nil {
		return ReleaseReport{}, err
	}
	if status != "observing" || clusterID == nil || commandID == nil || reservationID == nil {
		return ReleaseReport{}, fmt.Errorf("%w: release must be observing with durable execution facts", ErrConflict)
	}
	var commandStatus, reservationStatus string
	var commandResult json.RawMessage
	if err = tx.QueryRow(ctx, `SELECT status,COALESCE(result,'{}'::jsonb) FROM agent_commands WHERE id=$1`, *commandID).Scan(&commandStatus, &commandResult); err != nil {
		return ReleaseReport{}, err
	}
	if err = tx.QueryRow(ctx, `SELECT status FROM placement_reservations WHERE id=$1`, *reservationID).Scan(&reservationStatus); err != nil {
		return ReleaseReport{}, err
	}
	if commandStatus != "succeeded" || reservationStatus != "committed" {
		return ReleaseReport{}, fmt.Errorf("%w: release execution is not durably committed", ErrConflict)
	}
	namespace := "kupilot-" + environmentID[:8]
	var workloadSummary json.RawMessage
	err = tx.QueryRow(ctx, `SELECT summary FROM cluster_resource_summaries
		WHERE cluster_id=$1 AND namespace=$2 AND kind=$3 AND name=$4 AND deleted=false AND summary->>'release_id'=$5
		ORDER BY last_seen_at DESC LIMIT 1`, *clusterID, namespace, workloadKind, applicationName, releaseID).Scan(&workloadSummary)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseReport{}, fmt.Errorf("%w: release workload has not been observed", ErrConflict)
	}
	if err != nil {
		return ReleaseReport{}, err
	}
	var workloadFields map[string]any
	if err = json.Unmarshal(workloadSummary, &workloadFields); err != nil {
		return ReleaseReport{}, err
	}
	desired, ready := integerField(workloadFields, "desired_replicas"), integerField(workloadFields, "ready_replicas")
	if desired < 1 || ready < desired {
		return ReleaseReport{}, fmt.Errorf("%w: release workload is not ready", ErrConflict)
	}
	var podCount, readyPods, restarts int64
	rows, err := tx.Query(ctx, `SELECT summary FROM cluster_resource_summaries WHERE cluster_id=$1 AND namespace=$2 AND kind='Pod' AND deleted=false AND summary->>'release_id'=$3`, *clusterID, namespace, releaseID)
	if err != nil {
		return ReleaseReport{}, err
	}
	for rows.Next() {
		var summary json.RawMessage
		var fields map[string]any
		if err = rows.Scan(&summary); err != nil {
			rows.Close()
			return ReleaseReport{}, err
		}
		if err = json.Unmarshal(summary, &fields); err != nil {
			rows.Close()
			return ReleaseReport{}, err
		}
		podCount++
		if stringField(fields, "phase") == "Running" && allContainersReady(fields["containers"]) {
			readyPods++
		}
		restarts += containerRestarts(fields["containers"])
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return ReleaseReport{}, err
	}
	metrics, _ := json.Marshal(map[string]any{"desired_replicas": desired, "ready_replicas": ready, "pod_count": podCount, "ready_pods": readyPods, "container_restarts": restarts})
	safeExecutionResult := tenantSafeReleaseExecutionResult(commandResult)
	stages := map[string]any{
		"snapshot":    map[string]any{"checksum": snapshotChecksum, "verified": true},
		"execution":   map[string]any{"command_status": commandStatus, "reservation_status": reservationStatus, "result": safeExecutionResult},
		"observation": map[string]any{"workload_kind": workloadKind, "workload_name": applicationName, "desired_replicas": desired, "ready_replicas": ready},
	}
	if rollbackOfID != nil && rollbackTargetID != nil {
		var targetReport ReleaseReport
		err = tx.QueryRow(ctx, `SELECT rr.id,rr.release_id,rr.result,rr.stage_results,rr.metrics_delta,rr.checksum,rr.generated_at
			FROM release_reports rr JOIN releases target ON target.id=rr.release_id
			WHERE rr.tenant_id=$1 AND rr.release_id=$2 AND target.id=$2`, principal.TenantID, *rollbackTargetID).
			Scan(&targetReport.ID, &targetReport.ReleaseID, &targetReport.Result, &targetReport.StageResults, &targetReport.MetricsDelta, &targetReport.Checksum, &targetReport.GeneratedAt)
		if err != nil || targetReport.Result != "succeeded" || targetReport.Checksum != releaseReportChecksum(targetReport.ReleaseID, targetReport.Result, targetReport.StageResults, targetReport.MetricsDelta) {
			return ReleaseReport{}, fmt.Errorf("%w: rollback target report is missing or invalid", ErrConflict)
		}
		stages["rollback"] = map[string]any{"rollback_of_release_id": *rollbackOfID, "rollback_target_release_id": *rollbackTargetID, "target_report_checksum": targetReport.Checksum, "target_snapshot_checksum": snapshotChecksum}
	}
	if environmentType == "production" && rollbackTargetID == nil {
		var verificationID, verificationResult, verificationChecksum string
		if err = tx.QueryRow(ctx, `SELECT id,result,snapshot_checksum FROM test_verifications WHERE tenant_id=$1 AND release_id=$2 ORDER BY created_at DESC,id DESC LIMIT 1`, principal.TenantID, releaseID).Scan(&verificationID, &verificationResult, &verificationChecksum); err != nil {
			return ReleaseReport{}, err
		}
		var approvalID, approvalStatus, approvalChecksum string
		if err = tx.QueryRow(ctx, `SELECT id,status,snapshot_checksum FROM approvals WHERE tenant_id=$1 AND release_id=$2 AND status='approved' ORDER BY decided_at DESC,id DESC LIMIT 1`, principal.TenantID, releaseID).Scan(&approvalID, &approvalStatus, &approvalChecksum); err != nil {
			return ReleaseReport{}, err
		}
		if verificationResult != "passed" || verificationChecksum != governanceChecksum || approvalStatus != "approved" || approvalChecksum != governanceChecksum {
			return ReleaseReport{}, fmt.Errorf("%w: production governance evidence no longer matches", ErrConflict)
		}
		stages["governance"] = map[string]any{"governance_checksum": governanceChecksum, "verification_id": verificationID, "verification_result": verificationResult, "approval_id": approvalID, "approval_status": approvalStatus}
	}
	stageResults, _ := json.Marshal(stages)
	checksum := releaseReportChecksum(releaseID, "succeeded", stageResults, metrics)
	var report ReleaseReport
	err = tx.QueryRow(ctx, `INSERT INTO release_reports(id,tenant_id,release_id,result,stage_results,metrics_delta,checksum)
		VALUES($1,$2,$3,'succeeded',$4,$5,$6)
		RETURNING id,release_id,result,stage_results,metrics_delta,checksum,generated_at`, uuid.NewString(), principal.TenantID, releaseID, stageResults, metrics, checksum).
		Scan(&report.ID, &report.ReleaseID, &report.Result, &report.StageResults, &report.MetricsDelta, &report.Checksum, &report.GeneratedAt)
	if err != nil {
		return ReleaseReport{}, err
	}
	report.ChecksumValid = true
	if _, err = tx.Exec(ctx, `UPDATE releases SET status='succeeded',finished_at=now(),updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND tenant_id=$2 AND status='observing'`, releaseID, principal.TenantID); err != nil {
		return ReleaseReport{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.complete", "release", releaseID, cmd, map[string]any{"report_id": report.ID, "report_checksum": checksum, "result": report.Result}); err != nil {
		return ReleaseReport{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "release.complete:"+releaseID, cmd, 201, report.ID, report); err != nil {
		return ReleaseReport{}, err
	}
	return report, tx.Commit(ctx)
}

func tenantSafeReleaseExecutionResult(result json.RawMessage) map[string]any {
	var fields map[string]any
	if json.Unmarshal(result, &fields) != nil {
		return map[string]any{}
	}
	return map[string]any{
		"api_version":     stringField(fields, "api_version"),
		"kind":            stringField(fields, "kind"),
		"name":            stringField(fields, "name"),
		"ready_replicas":  integerField(fields, "ready_replicas"),
		"execution_count": integerField(fields, "execution_count"),
	}
}

func (s *Store) GetReleaseReport(ctx context.Context, principal identity.Principal, releaseID string) (ReleaseReport, error) {
	if err := s.requireAllowed(ctx, principal, "release", "read"); err != nil {
		return ReleaseReport{}, err
	}
	if validateID(releaseID) != nil {
		return ReleaseReport{}, ErrInvalidInput
	}
	var report ReleaseReport
	err := s.DB.QueryRow(ctx, `SELECT id,release_id,result,stage_results,metrics_delta,checksum,generated_at FROM release_reports WHERE tenant_id=$1 AND release_id=$2`, principal.TenantID, releaseID).
		Scan(&report.ID, &report.ReleaseID, &report.Result, &report.StageResults, &report.MetricsDelta, &report.Checksum, &report.GeneratedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseReport{}, ErrNotFound
	}
	if err != nil {
		return ReleaseReport{}, err
	}
	report.ChecksumValid = report.Checksum == releaseReportChecksum(report.ReleaseID, report.Result, report.StageResults, report.MetricsDelta)
	return report, nil
}

func releaseReportChecksum(releaseID, result string, stages, metrics json.RawMessage) string {
	stages = canonicalReportJSON(stages)
	metrics = canonicalReportJSON(metrics)
	payload, _ := json.Marshal(struct {
		ReleaseID string          `json:"release_id"`
		Result    string          `json:"result"`
		Stages    json.RawMessage `json:"stage_results"`
		Metrics   json.RawMessage `json:"metrics_delta"`
	}{releaseID, result, stages, metrics})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func canonicalReportJSON(value json.RawMessage) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return value
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		return value
	}
	return canonical
}
