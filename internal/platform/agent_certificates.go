package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/pki"
)

var (
	ErrAgentBootstrapSession    = errors.New("invalid or expired agent bootstrap session")
	ErrAgentCertificateIdentity = errors.New("agent certificate identity is not active")
	ErrAgentCertificateRotation = errors.New("agent certificate rotation rejected")
)

type AgentCertificate struct {
	ID                   string     `json:"id"`
	ClusterID            string     `json:"cluster_id"`
	AgentID              string     `json:"agent_id"`
	SerialHex            string     `json:"serial_hex"`
	FingerprintSHA256    string     `json:"fingerprint_sha256"`
	PublicKeyFingerprint string     `json:"public_key_fingerprint"`
	Status               string     `json:"status"`
	NotBefore            time.Time  `json:"not_before"`
	NotAfter             time.Time  `json:"not_after"`
	RevokedAt            *time.Time `json:"revoked_at,omitempty"`
	RevocationReason     string     `json:"revocation_reason,omitempty"`
	SupersededBy         *string    `json:"superseded_by,omitempty"`
	RotatedFrom          *string    `json:"rotated_from,omitempty"`
	RotationRequestID    *string    `json:"rotation_request_id,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	CertificatePEM       string     `json:"certificate_pem,omitempty"`
	CACertificatePEM     string     `json:"ca_certificate_pem,omitempty"`
}

// ValidateAgentCertificate is the application-level revocation check performed
// after TLS chain verification. TLS alone cannot observe database revocation or
// supersession state.
func (s *Store) ValidateAgentCertificate(ctx context.Context, serialHex, clusterID, agentID string) error {
	serialHex = strings.ToLower(strings.TrimSpace(serialHex))
	agentID = strings.TrimSpace(agentID)
	if serialHex == "" || agentID == "" || validateID(clusterID) != nil {
		return ErrAgentCertificateIdentity
	}
	var status string
	var notAfter time.Time
	err := s.DB.QueryRow(ctx, `SELECT status,not_after FROM agent_certificates WHERE serial_hex=$1 AND cluster_id=$2 AND agent_id=$3`, serialHex, clusterID, agentID).Scan(&status, &notAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentCertificateIdentity
	}
	if err != nil {
		return err
	}
	if status == "active" && !time.Now().Before(notAfter) {
		_, _ = s.DB.Exec(ctx, `UPDATE agent_certificates SET status='expired' WHERE serial_hex=$1 AND status='active' AND not_after<=now()`, serialHex)
		status = "expired"
	}
	if status != "active" {
		return ErrAgentCertificateIdentity
	}
	return nil
}

// RotateAgentCertificate rotates an Agent identity while the caller is
// authenticated with its current client certificate. The request ID makes a
// lost response replayable without creating another certificate.
func (s *Store) RotateAgentCertificate(ctx context.Context, currentSerialHex, clusterID, agentID, requestID string, csrPEM []byte) (AgentCertificate, error) {
	if s.AgentCA == nil {
		return AgentCertificate{}, fmt.Errorf("agent certificate authority is not configured")
	}
	currentSerialHex = strings.ToLower(strings.TrimSpace(currentSerialHex))
	agentID = strings.TrimSpace(agentID)
	if currentSerialHex == "" || agentID == "" || validateID(clusterID) != nil || validateID(requestID) != nil {
		return AgentCertificate{}, ErrAgentCertificateRotation
	}
	if len(csrPEM) == 0 || len(csrPEM) > 32*1024 {
		return AgentCertificate{}, fmt.Errorf("%w: csr_pem is required and must not exceed 32 KiB", ErrInvalidInput)
	}
	publicKeyFingerprint, err := pki.CSRPublicKeyFingerprint(csrPEM)
	if err != nil {
		return AgentCertificate{}, fmt.Errorf("%w: invalid CSR", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentCertificate{}, err
	}
	defer tx.Rollback(ctx)
	var currentID, status string
	var notAfter time.Time
	err = tx.QueryRow(ctx, `SELECT id,status,not_after FROM agent_certificates WHERE serial_hex=$1 AND cluster_id=$2 AND agent_id=$3 FOR UPDATE`, currentSerialHex, clusterID, agentID).Scan(&currentID, &status, &notAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentCertificate{}, ErrAgentCertificateIdentity
	}
	if err != nil {
		return AgentCertificate{}, err
	}
	if status == "active" && !time.Now().Before(notAfter) {
		if _, err = tx.Exec(ctx, `UPDATE agent_certificates SET status='expired' WHERE id=$1`, currentID); err != nil {
			return AgentCertificate{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return AgentCertificate{}, err
		}
		return AgentCertificate{}, ErrAgentCertificateIdentity
	}
	if status == "superseded" {
		var replay AgentCertificate
		err = tx.QueryRow(ctx, `SELECT id,cluster_id,agent_id,serial_hex,fingerprint_sha256,public_key_fingerprint,status,not_before,not_after,created_at,certificate_pem FROM agent_certificates WHERE rotated_from=$1 AND rotation_request_id=$2`, currentID, requestID).Scan(&replay.ID, &replay.ClusterID, &replay.AgentID, &replay.SerialHex, &replay.FingerprintSHA256, &replay.PublicKeyFingerprint, &replay.Status, &replay.NotBefore, &replay.NotAfter, &replay.CreatedAt, &replay.CertificatePEM)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && replay.PublicKeyFingerprint != publicKeyFingerprint) {
			return AgentCertificate{}, ErrAgentCertificateRotation
		}
		if err != nil {
			return AgentCertificate{}, err
		}
		replay.CACertificatePEM = string(s.AgentCA.CertificatePEM)
		return replay, tx.Commit(ctx)
	}
	if status != "active" {
		return AgentCertificate{}, ErrAgentCertificateIdentity
	}
	signed, err := s.AgentCA.SignAgentCSR(csrPEM, publicKeyFingerprint, clusterID, agentID, 24*time.Hour)
	if err != nil {
		return AgentCertificate{}, err
	}
	newID := uuid.NewString()
	item := AgentCertificate{ID: newID, ClusterID: clusterID, AgentID: agentID, SerialHex: signed.SerialHex, FingerprintSHA256: signed.FingerprintSHA256, PublicKeyFingerprint: signed.PublicKeyFingerprint, Status: "active", NotBefore: signed.NotBefore, NotAfter: signed.NotAfter, CertificatePEM: string(signed.PEM), CACertificatePEM: string(s.AgentCA.CertificatePEM), RotatedFrom: &currentID, RotationRequestID: &requestID}
	if _, err = tx.Exec(ctx, `UPDATE agent_certificates SET status='superseded' WHERE id=$1 AND status='active'`, currentID); err != nil {
		return AgentCertificate{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO agent_certificates(id,cluster_id,agent_id,serial_hex,fingerprint_sha256,certificate_pem,public_key_fingerprint,status,not_before,not_after,rotated_from,rotation_request_id) VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8,$9,$10,$11) RETURNING created_at`, item.ID, item.ClusterID, item.AgentID, item.SerialHex, item.FingerprintSHA256, item.CertificatePEM, item.PublicKeyFingerprint, item.NotBefore, item.NotAfter, currentID, requestID).Scan(&item.CreatedAt)
	if err != nil {
		return AgentCertificate{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE agent_certificates SET superseded_by=$1 WHERE id=$2`, newID, currentID); err != nil {
		return AgentCertificate{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_registration_events(id,cluster_id,event_type,result) VALUES($1,$2,'certificate.rotate','success')`, uuid.NewString(), clusterID); err != nil {
		return AgentCertificate{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'agent_certificate',$2,'agent_certificate.rotated.v1',jsonb_build_object('cluster_id',$3::text,'agent_id',$4::text,'previous_certificate_id',$5::text,'rotation_request_id',$6::text))`, uuid.NewString(), newID, clusterID, agentID, currentID, requestID); err != nil {
		return AgentCertificate{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) IssueAgentCertificate(ctx context.Context, sessionID string, csrPEM []byte) (AgentCertificate, error) {
	if s.AgentCA == nil {
		return AgentCertificate{}, fmt.Errorf("agent certificate authority is not configured")
	}
	if err := validateID(sessionID); err != nil {
		return AgentCertificate{}, ErrAgentBootstrapSession
	}
	if len(csrPEM) == 0 || len(csrPEM) > 32*1024 {
		return AgentCertificate{}, fmt.Errorf("%w: csr_pem is required and must not exceed 32 KiB", ErrInvalidInput)
	}
	fingerprint, err := pki.CSRPublicKeyFingerprint(csrPEM)
	if err != nil {
		return AgentCertificate{}, fmt.Errorf("%w: invalid CSR", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentCertificate{}, err
	}
	defer tx.Rollback(ctx)
	var tokenID, clusterID, agentID, expectedFingerprint, status string
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `SELECT token_id,cluster_id,agent_id,public_key_fingerprint,status,expires_at FROM agent_bootstrap_sessions WHERE id=$1 FOR UPDATE`, sessionID).Scan(&tokenID, &clusterID, &agentID, &expectedFingerprint, &status, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) || status == "expired" || status == "revoked" || time.Now().After(expiresAt) {
		return AgentCertificate{}, ErrAgentBootstrapSession
	}
	if err != nil {
		return AgentCertificate{}, err
	}
	if fingerprint != expectedFingerprint {
		return AgentCertificate{}, pki.ErrPublicKeyFingerprint
	}
	var existing AgentCertificate
	err = tx.QueryRow(ctx, `SELECT id,cluster_id,agent_id,serial_hex,fingerprint_sha256,public_key_fingerprint,status,not_before,not_after,revoked_at,revocation_reason,created_at,certificate_pem FROM agent_certificates WHERE bootstrap_session_id=$1`, sessionID).Scan(&existing.ID, &existing.ClusterID, &existing.AgentID, &existing.SerialHex, &existing.FingerprintSHA256, &existing.PublicKeyFingerprint, &existing.Status, &existing.NotBefore, &existing.NotAfter, &existing.RevokedAt, &existing.RevocationReason, &existing.CreatedAt, &existing.CertificatePEM)
	if err == nil {
		existing.CACertificatePEM = string(s.AgentCA.CertificatePEM)
		return existing, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return AgentCertificate{}, err
	}
	if status != "pending_certificate" {
		return AgentCertificate{}, ErrAgentBootstrapSession
	}
	signed, err := s.AgentCA.SignAgentCSR(csrPEM, expectedFingerprint, clusterID, agentID, 24*time.Hour)
	if err != nil {
		return AgentCertificate{}, err
	}
	item := AgentCertificate{ID: uuid.NewString(), ClusterID: clusterID, AgentID: agentID, SerialHex: signed.SerialHex, FingerprintSHA256: signed.FingerprintSHA256, PublicKeyFingerprint: signed.PublicKeyFingerprint, Status: "active", NotBefore: signed.NotBefore, NotAfter: signed.NotAfter, CertificatePEM: string(signed.PEM), CACertificatePEM: string(s.AgentCA.CertificatePEM)}
	err = tx.QueryRow(ctx, `INSERT INTO agent_certificates(id,bootstrap_session_id,cluster_id,agent_id,serial_hex,fingerprint_sha256,certificate_pem,public_key_fingerprint,status,not_before,not_after) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'active',$9,$10) RETURNING created_at`, item.ID, sessionID, item.ClusterID, item.AgentID, item.SerialHex, item.FingerprintSHA256, item.CertificatePEM, item.PublicKeyFingerprint, item.NotBefore, item.NotAfter).Scan(&item.CreatedAt)
	if err != nil {
		return AgentCertificate{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE agent_bootstrap_sessions SET status='certificate_issued',consumed_at=now(),updated_at=now() WHERE id=$1`, sessionID); err != nil {
		return AgentCertificate{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_registration_events(id,cluster_id,token_id,bootstrap_session_id,event_type,result) VALUES($1,$2,$3,$4,'certificate.issue','success')`, uuid.NewString(), clusterID, tokenID, sessionID); err != nil {
		return AgentCertificate{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) ListAgentCertificates(ctx context.Context, p identity.Principal, clusterID string) ([]AgentCertificate, error) {
	if err := validateID(clusterID); err != nil {
		return nil, err
	}
	if err := s.requireAllowed(ctx, p, "agent_certificate", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,cluster_id,agent_id,serial_hex,fingerprint_sha256,public_key_fingerprint,status,not_before,not_after,revoked_at,revocation_reason,superseded_by,rotated_from,rotation_request_id,created_at FROM agent_certificates WHERE cluster_id=$1 ORDER BY created_at DESC`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentCertificate{}
	for rows.Next() {
		var item AgentCertificate
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.AgentID, &item.SerialHex, &item.FingerprintSHA256, &item.PublicKeyFingerprint, &item.Status, &item.NotBefore, &item.NotAfter, &item.RevokedAt, &item.RevocationReason, &item.SupersededBy, &item.RotatedFrom, &item.RotationRequestID, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeAgentCertificate(ctx context.Context, p identity.Principal, clusterID, serialHex, reason string, cmd Command) error {
	if err := validateID(clusterID); err != nil {
		return err
	}
	serialHex = strings.ToLower(strings.TrimSpace(serialHex))
	reason = strings.TrimSpace(reason)
	if serialHex == "" || reason == "" || len(reason) > 240 {
		return fmt.Errorf("%w: serial and a reason up to 240 characters are required", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, p, "agent_certificate", "revoke"); err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "agent_certificate.revoke:"+serialHex, cmd)
	if err != nil {
		return err
	}
	if replay != nil {
		return nil
	}
	var certificateID string
	err = tx.QueryRow(ctx, `UPDATE agent_certificates SET status='revoked',revoked_at=COALESCE(revoked_at,now()),revoked_by=COALESCE(revoked_by,$1),revocation_reason=CASE WHEN revocation_reason='' THEN $2 ELSE revocation_reason END WHERE cluster_id=$3 AND serial_hex=$4 AND status IN ('active','revoked') RETURNING id`, p.UserID, reason, clusterID, serialHex).Scan(&certificateID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "agent_certificate.revoke", "agent_certificate", certificateID, cmd, map[string]string{"cluster_id": clusterID, "serial_hex": serialHex, "reason": reason}); err != nil {
		return err
	}
	if err = completeIdempotency(ctx, tx, p, "agent_certificate.revoke:"+serialHex, cmd, 204, certificateID, map[string]string{"id": certificateID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
