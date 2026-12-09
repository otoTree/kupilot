package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

const (
	defaultReleaseLogTailLines    = 200
	defaultReleaseLogSinceSeconds = 3600
	maxReleaseLogTailLines        = 500
	maxReleaseLogSinceSeconds     = 86400
	releaseLogMaxBytes            = 128 * 1024
)

type ReleaseLogRequest struct {
	PodName      string `json:"pod_name,omitempty"`
	TailLines    int64  `json:"tail_lines,omitempty"`
	SinceSeconds int64  `json:"since_seconds,omitempty"`
}

type ReleaseLogSubmission struct {
	ID          string    `json:"id"`
	ReleaseID   string    `json:"release_id"`
	OperationID string    `json:"operation_id"`
	Status      string    `json:"status"`
	Deadline    time.Time `json:"deadline"`
}

type ReleaseLogView struct {
	ID          string     `json:"id"`
	ReleaseID   string     `json:"release_id"`
	OperationID string     `json:"operation_id"`
	Status      string     `json:"status"`
	PodName     string     `json:"pod_name,omitempty"`
	Container   string     `json:"container,omitempty"`
	Logs        string     `json:"logs,omitempty"`
	Lines       int        `json:"lines"`
	Truncated   bool       `json:"truncated"`
	CollectedAt *time.Time `json:"collected_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	ErrorCode   string     `json:"error_code,omitempty"`
}

func (s *Store) CreateReleaseLogRequest(ctx context.Context, principal identity.Principal, releaseID string, input ReleaseLogRequest, cmd Command) (ReleaseLogSubmission, error) {
	if err := s.requireAllowed(ctx, principal, "release", "read"); err != nil {
		return ReleaseLogSubmission{}, err
	}
	if validateID(releaseID) != nil {
		return ReleaseLogSubmission{}, fmt.Errorf("%w: invalid release ID", ErrInvalidInput)
	}
	input.PodName = strings.TrimSpace(input.PodName)
	if input.TailLines == 0 {
		input.TailLines = defaultReleaseLogTailLines
	}
	if input.SinceSeconds == 0 {
		input.SinceSeconds = defaultReleaseLogSinceSeconds
	}
	if (input.PodName != "" && !namespacePatternForReleaseLog.MatchString(input.PodName)) || input.TailLines < 1 || input.TailLines > maxReleaseLogTailLines || input.SinceSeconds < 1 || input.SinceSeconds > maxReleaseLogSinceSeconds {
		return ReleaseLogSubmission{}, fmt.Errorf("%w: invalid or unbounded release log request", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ReleaseLogSubmission{}, err
	}
	defer tx.Rollback(ctx)
	idempotencyOperation := "release.logs:" + releaseID
	replay, err := claimIdempotency(ctx, tx, principal, idempotencyOperation, cmd)
	if err != nil {
		return ReleaseLogSubmission{}, err
	}
	if replay != nil {
		var submission ReleaseLogSubmission
		return submission, json.Unmarshal(replay, &submission)
	}
	var environmentID, clusterID, agentID string
	err = tx.QueryRow(ctx, `SELECT r.environment_id,pt.cluster_id,c.agent_id
		FROM releases r JOIN placement_reservations pr ON pr.id=r.reservation_id
		JOIN placement_targets pt ON pt.id=pr.target_id JOIN clusters c ON c.id=pt.cluster_id
		WHERE r.id=$1 AND r.tenant_id=$2 AND r.status IN ('deploying','observing','succeeded','failed','paused') AND c.status='ready' AND COALESCE(c.agent_id,'')<>''`, releaseID, principal.TenantID).
		Scan(&environmentID, &clusterID, &agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseLogSubmission{}, fmt.Errorf("%w: release has no connected execution target", ErrConflict)
	}
	if err != nil {
		return ReleaseLogSubmission{}, err
	}
	namespace := "kupilot-" + environmentID[:8]
	if input.PodName != "" {
		var belongs bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cluster_resource_summaries WHERE cluster_id=$1 AND namespace=$2 AND kind='Pod' AND name=$3 AND deleted=false AND summary->>'release_id'=$4)`, clusterID, namespace, input.PodName, releaseID).Scan(&belongs); err != nil {
			return ReleaseLogSubmission{}, err
		}
		if !belongs {
			return ReleaseLogSubmission{}, fmt.Errorf("%w: Pod does not belong to the release", ErrConflict)
		}
	}
	payload, _ := json.Marshal(map[string]any{"release_id": releaseID, "pod_name": input.PodName, "tail_lines": input.TailLines, "since_seconds": input.SinceSeconds, "max_bytes": releaseLogMaxBytes})
	commandID, operationID := uuid.NewString(), uuid.NewString()
	deadline := time.Now().UTC().Add(2 * time.Minute)
	if _, err = tx.Exec(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'release',$5,'release.logs','pending',0,$6,$7)`, operationID, principal.TenantID, principal.UserID, cmd.RequestID, releaseID, cmd.IdempotencyKey, cmd.RequestHash); err != nil {
		return ReleaseLogSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'Release log request queued')`, operationID); err != nil {
		return ReleaseLogSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,'get_release_logs.v1',$7,$8,$9)`, commandID, principal.TenantID, clusterID, agentID, operationID, principal.UserID, namespace, payload, deadline); err != nil {
		return ReleaseLogSubmission{}, err
	}
	submission := ReleaseLogSubmission{ID: commandID, ReleaseID: releaseID, OperationID: operationID, Status: "queued", Deadline: deadline}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.logs", "release", releaseID, Command{RequestID: cmd.RequestID, IdempotencyKey: cmd.IdempotencyKey, RequestHash: cmd.RequestHash, OperationID: &operationID}, map[string]any{"log_request_id": commandID, "tail_lines": input.TailLines, "since_seconds": input.SinceSeconds}); err != nil {
		return ReleaseLogSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, idempotencyOperation, cmd, 202, commandID, submission); err != nil {
		return ReleaseLogSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}

func (s *Store) GetReleaseLogRequest(ctx context.Context, principal identity.Principal, releaseID, requestID string) (ReleaseLogView, error) {
	if err := s.requireAllowed(ctx, principal, "release", "read"); err != nil {
		return ReleaseLogView{}, err
	}
	if validateID(releaseID) != nil || validateID(requestID) != nil {
		return ReleaseLogView{}, fmt.Errorf("%w: invalid release log request ID", ErrInvalidInput)
	}
	var view ReleaseLogView
	var result, commandError json.RawMessage
	err := s.DB.QueryRow(ctx, `SELECT ac.id,ac.operation_id,ac.status,ac.result,ac.error,ac.completed_at
		FROM agent_commands ac JOIN releases r ON r.id=$1 AND r.tenant_id=ac.tenant_id
		WHERE ac.id=$2 AND ac.tenant_id=$3 AND ac.type='get_release_logs.v1' AND ac.payload->>'release_id'=$1::text`, releaseID, requestID, principal.TenantID).
		Scan(&view.ID, &view.OperationID, &view.Status, &result, &commandError, &view.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseLogView{}, ErrNotFound
	}
	if err != nil {
		return ReleaseLogView{}, err
	}
	view.ReleaseID = releaseID
	if len(result) > 0 {
		var safe struct {
			PodName     string     `json:"pod_name"`
			Container   string     `json:"container"`
			Logs        string     `json:"logs"`
			Lines       int        `json:"lines"`
			Truncated   bool       `json:"truncated"`
			CollectedAt *time.Time `json:"collected_at"`
		}
		if err = json.Unmarshal(result, &safe); err != nil {
			return ReleaseLogView{}, fmt.Errorf("decode persisted release log result: %w", err)
		}
		view.PodName, view.Container, view.Logs, view.Lines, view.Truncated, view.CollectedAt = safe.PodName, safe.Container, safe.Logs, safe.Lines, safe.Truncated, safe.CollectedAt
	}
	if len(commandError) > 0 {
		var safe struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(commandError, &safe)
		view.ErrorCode = safe.Code
	}
	return view, nil
}

var namespacePatternForReleaseLog = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
