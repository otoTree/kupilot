package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type ReleaseWindow struct {
	ReleaseID          string    `json:"release_id"`
	Start              time.Time `json:"start"`
	End                time.Time `json:"end"`
	GovernanceChecksum string    `json:"governance_checksum"`
	Status             string    `json:"status"`
	ResourceVersion    int64     `json:"resource_version"`
}

type TestVerification struct {
	ID               string          `json:"id"`
	ReleaseID        string          `json:"release_id"`
	VerifierID       string          `json:"verifier_id"`
	Result           string          `json:"result"`
	Comment          string          `json:"comment,omitempty"`
	Evidence         json.RawMessage `json:"evidence"`
	SnapshotChecksum string          `json:"snapshot_checksum"`
	ExpiresAt        time.Time       `json:"expires_at"`
	CreatedAt        time.Time       `json:"created_at"`
}

func (s *Store) SetReleaseWindow(ctx context.Context, principal identity.Principal, releaseID string, start, end time.Time, expectedVersion int64, cmd Command) (ReleaseWindow, error) {
	if err := s.requireAllowed(ctx, principal, "release", "submit"); err != nil {
		return ReleaseWindow{}, err
	}
	start, end = start.UTC(), end.UTC()
	if validateID(releaseID) != nil || expectedVersion < 1 || start.Before(time.Now().UTC().Add(-5*time.Minute)) || !end.After(start) || end.Sub(start) > 24*time.Hour {
		return ReleaseWindow{}, fmt.Errorf("%w: release window must be current, ordered and no longer than 24 hours", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ReleaseWindow{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "release.window:"+releaseID, cmd)
	if err != nil {
		return ReleaseWindow{}, err
	}
	if replay != nil {
		var window ReleaseWindow
		return window, json.Unmarshal(replay, &window)
	}
	var environmentType, status string
	var resourceVersion int64
	var manifest, configRefs json.RawMessage
	var imageDigest string
	err = tx.QueryRow(ctx, `SELECT e.type,r.status,r.resource_version,rs.manifest,rs.image_digest,rs.config_refs
		FROM releases r JOIN environments e ON e.id=r.environment_id JOIN release_snapshots rs ON rs.release_id=r.id
		WHERE r.id=$1 AND r.tenant_id=$2 FOR UPDATE OF r`, releaseID, principal.TenantID).
		Scan(&environmentType, &status, &resourceVersion, &manifest, &imageDigest, &configRefs)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseWindow{}, ErrNotFound
	}
	if err != nil {
		return ReleaseWindow{}, err
	}
	if environmentType != "production" || (status != "draft" && status != "awaiting_approval" && status != "ready") {
		return ReleaseWindow{}, fmt.Errorf("%w: only an unexecuted production release can change its window", ErrConflict)
	}
	if resourceVersion != expectedVersion {
		return ReleaseWindow{}, ErrConflict
	}
	checksum := governanceChecksum(manifest, imageDigest, configRefs, start, end)
	if _, err = tx.Exec(ctx, `UPDATE approvals SET status='revoked',revoked_at=now(),revoke_reason='RELEASE_GOVERNANCE_CHANGED' WHERE release_id=$1 AND status IN ('pending','approved')`, releaseID); err != nil {
		return ReleaseWindow{}, err
	}
	var window ReleaseWindow
	err = tx.QueryRow(ctx, `UPDATE releases SET release_window_start=$1,release_window_end=$2,governance_checksum=$3,
		status=CASE WHEN status IN ('awaiting_approval','ready') THEN 'draft' ELSE status END,approved_at=NULL,updated_at=now(),resource_version=resource_version+1
		WHERE id=$4 RETURNING id,release_window_start,release_window_end,governance_checksum,status,resource_version`, start, end, checksum, releaseID).
		Scan(&window.ReleaseID, &window.Start, &window.End, &window.GovernanceChecksum, &window.Status, &window.ResourceVersion)
	if err != nil {
		return ReleaseWindow{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.window", "release", releaseID, cmd, map[string]any{"start": start, "end": end, "governance_checksum": checksum, "approvals_revoked": status != "draft"}); err != nil {
		return ReleaseWindow{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "release.window:"+releaseID, cmd, 200, releaseID, window); err != nil {
		return ReleaseWindow{}, err
	}
	return window, tx.Commit(ctx)
}

func (s *Store) CreateTestVerification(ctx context.Context, principal identity.Principal, releaseID, result, comment string, evidence json.RawMessage, cmd Command) (TestVerification, error) {
	if err := s.requireAllowed(ctx, principal, "release", "verify_test"); err != nil {
		return TestVerification{}, err
	}
	result, comment = strings.TrimSpace(result), strings.TrimSpace(comment)
	if validateID(releaseID) != nil || (result != "passed" && result != "failed") || len(comment) > 2000 || len(evidence) == 0 || len(evidence) > 64*1024 || !json.Valid(evidence) {
		return TestVerification{}, fmt.Errorf("%w: invalid test verification", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return TestVerification{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "release.verify_test:"+releaseID, cmd)
	if err != nil {
		return TestVerification{}, err
	}
	if replay != nil {
		var verification TestVerification
		return verification, json.Unmarshal(replay, &verification)
	}
	var checksum, environmentType, requester, status string
	err = tx.QueryRow(ctx, `SELECT r.governance_checksum,e.type,r.requested_by,r.status FROM releases r JOIN environments e ON e.id=r.environment_id WHERE r.id=$1 AND r.tenant_id=$2 FOR UPDATE OF r`, releaseID, principal.TenantID).
		Scan(&checksum, &environmentType, &requester, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return TestVerification{}, ErrNotFound
	}
	if err != nil {
		return TestVerification{}, err
	}
	if environmentType != "production" || checksum == "" || status != "draft" || requester == principal.UserID {
		return TestVerification{}, fmt.Errorf("%w: verification requires a windowed draft production release and a verifier different from the requester", ErrConflict)
	}
	var verification TestVerification
	err = tx.QueryRow(ctx, `INSERT INTO test_verifications(id,tenant_id,release_id,verifier_id,result,comment,evidence,snapshot_checksum,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,now()+interval '24 hours')
		RETURNING id,release_id,verifier_id,result,comment,evidence,snapshot_checksum,expires_at,created_at`, uuid.NewString(), principal.TenantID, releaseID, principal.UserID, result, comment, evidence, checksum).
		Scan(&verification.ID, &verification.ReleaseID, &verification.VerifierID, &verification.Result, &verification.Comment, &verification.Evidence, &verification.SnapshotChecksum, &verification.ExpiresAt, &verification.CreatedAt)
	if err != nil {
		return TestVerification{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.verify_test", "release", releaseID, cmd, map[string]any{"verification_id": verification.ID, "result": result, "snapshot_checksum": checksum}); err != nil {
		return TestVerification{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "release.verify_test:"+releaseID, cmd, 201, verification.ID, verification); err != nil {
		return TestVerification{}, err
	}
	return verification, tx.Commit(ctx)
}

func (s *Store) ListTestVerifications(ctx context.Context, principal identity.Principal, releaseID string) ([]TestVerification, error) {
	if err := s.requireAllowed(ctx, principal, "release", "read"); err != nil {
		return nil, err
	}
	if validateID(releaseID) != nil {
		return nil, ErrInvalidInput
	}
	rows, err := s.DB.Query(ctx, `SELECT tv.id,tv.release_id,tv.verifier_id,tv.result,tv.comment,tv.evidence,tv.snapshot_checksum,tv.expires_at,tv.created_at
		FROM test_verifications tv JOIN releases r ON r.id=tv.release_id AND r.tenant_id=tv.tenant_id
		WHERE tv.release_id=$1 AND tv.tenant_id=$2 ORDER BY tv.created_at DESC`, releaseID, principal.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []TestVerification{}
	for rows.Next() {
		var item TestVerification
		if err = rows.Scan(&item.ID, &item.ReleaseID, &item.VerifierID, &item.Result, &item.Comment, &item.Evidence, &item.SnapshotChecksum, &item.ExpiresAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func governanceChecksum(manifest json.RawMessage, imageDigest string, configRefs json.RawMessage, start, end time.Time) string {
	payload, _ := json.Marshal(struct {
		Manifest    json.RawMessage `json:"manifest"`
		ImageDigest string          `json:"image_digest"`
		ConfigRefs  json.RawMessage `json:"config_refs"`
		WindowStart string          `json:"window_start"`
		WindowEnd   string          `json:"window_end"`
	}{manifest, imageDigest, configRefs, start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano)})
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}
