package platform

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

var ErrAgentRegistrationToken = errors.New("invalid, expired, revoked, or already used agent registration token")

type AgentRegistrationToken struct {
	ID              string     `json:"id"`
	ClusterID       string     `json:"cluster_id"`
	Label           string     `json:"label"`
	ExpiresAt       time.Time  `json:"expires_at"`
	UsedAt          *time.Time `json:"used_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	ResourceVersion int64      `json:"resource_version"`
	Token           string     `json:"token,omitempty"`
}

type AgentBootstrapSession struct {
	ID                   string    `json:"id"`
	ClusterID            string    `json:"cluster_id"`
	ExchangeID           string    `json:"exchange_id"`
	AgentID              string    `json:"agent_id"`
	ProtocolVersion      string    `json:"protocol_version"`
	PublicKeyFingerprint string    `json:"public_key_fingerprint"`
	Status               string    `json:"status"`
	ExpiresAt            time.Time `json:"expires_at"`
	CreatedAt            time.Time `json:"created_at"`
}

type AgentRegistrationExchange struct {
	Token                string
	ClusterID            string
	ExchangeID           string
	AgentID              string
	ProtocolVersion      string
	PublicKeyFingerprint string
	RemoteAddress        string
	UserAgent            string
}

func (s *Store) IssueAgentRegistrationToken(ctx context.Context, p identity.Principal, clusterID, label string, ttl time.Duration, cmd Command) (AgentRegistrationToken, error) {
	if err := validateID(clusterID); err != nil {
		return AgentRegistrationToken{}, err
	}
	if err := s.requireAllowed(ctx, p, "agent_registration", "manage"); err != nil {
		return AgentRegistrationToken{}, err
	}
	label = strings.TrimSpace(label)
	if len(label) > 120 {
		return AgentRegistrationToken{}, fmt.Errorf("%w: token label must not exceed 120 characters", ErrInvalidInput)
	}
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	if ttl < time.Minute || ttl > 24*time.Hour {
		return AgentRegistrationToken{}, fmt.Errorf("%w: token ttl must be between 1 minute and 24 hours", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentRegistrationToken{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "agent_registration.issue:"+clusterID, cmd)
	if err != nil {
		return AgentRegistrationToken{}, err
	}
	if replay != nil {
		var item AgentRegistrationToken
		if err = json.Unmarshal(replay, &item); err != nil {
			return item, err
		}
		return item, nil
	}
	var clusterExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM clusters WHERE id=$1)`, clusterID).Scan(&clusterExists); err != nil {
		return AgentRegistrationToken{}, err
	}
	if !clusterExists {
		return AgentRegistrationToken{}, ErrNotFound
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return AgentRegistrationToken{}, err
	}
	plaintext := "kpr_" + base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(plaintext))
	tokenHash := hex.EncodeToString(digest[:])
	item := AgentRegistrationToken{ID: uuid.NewString(), ClusterID: clusterID, Label: label, ExpiresAt: time.Now().UTC().Add(ttl), Token: plaintext}
	err = tx.QueryRow(ctx, `INSERT INTO agent_registration_tokens(id,cluster_id,token_hash,expires_at,created_by,label) VALUES($1,$2,$3,$4,$5,$6) RETURNING created_at,resource_version`, item.ID, item.ClusterID, tokenHash, item.ExpiresAt, p.UserID, item.Label).Scan(&item.CreatedAt, &item.ResourceVersion)
	if err != nil {
		return AgentRegistrationToken{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "agent_registration_token.issue", "agent_registration_token", item.ID, cmd, map[string]any{"cluster_id": clusterID, "label": label, "expires_at": item.ExpiresAt}); err != nil {
		return AgentRegistrationToken{}, err
	}
	storedResponse := item
	storedResponse.Token = ""
	if err = completeIdempotency(ctx, tx, p, "agent_registration.issue:"+clusterID, cmd, 201, item.ID, storedResponse); err != nil {
		return AgentRegistrationToken{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) ListAgentRegistrationTokens(ctx context.Context, p identity.Principal, clusterID string) ([]AgentRegistrationToken, error) {
	if err := validateID(clusterID); err != nil {
		return nil, err
	}
	if err := s.requireAllowed(ctx, p, "agent_registration", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,cluster_id,label,expires_at,used_at,revoked_at,created_at,resource_version FROM agent_registration_tokens WHERE cluster_id=$1 ORDER BY created_at DESC LIMIT 100`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentRegistrationToken{}
	for rows.Next() {
		var item AgentRegistrationToken
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.Label, &item.ExpiresAt, &item.UsedAt, &item.RevokedAt, &item.CreatedAt, &item.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeAgentRegistrationToken(ctx context.Context, p identity.Principal, clusterID, tokenID string, cmd Command) error {
	if err := validateID(clusterID); err != nil {
		return err
	}
	if err := validateID(tokenID); err != nil {
		return err
	}
	if err := s.requireAllowed(ctx, p, "agent_registration", "manage"); err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "agent_registration.revoke:"+tokenID, cmd)
	if err != nil {
		return err
	}
	if replay != nil {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE agent_registration_tokens SET revoked_at=COALESCE(revoked_at,now()),revoked_by=COALESCE(revoked_by,$1),resource_version=resource_version+CASE WHEN revoked_at IS NULL THEN 1 ELSE 0 END WHERE id=$2 AND cluster_id=$3`, p.UserID, tokenID, clusterID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "agent_registration_token.revoke", "agent_registration_token", tokenID, cmd, map[string]string{"cluster_id": clusterID}); err != nil {
		return err
	}
	if err = completeIdempotency(ctx, tx, p, "agent_registration.revoke:"+tokenID, cmd, 204, tokenID, map[string]string{"id": tokenID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ExchangeAgentRegistrationToken(ctx context.Context, input AgentRegistrationExchange) (AgentBootstrapSession, error) {
	if err := validateID(input.ClusterID); err != nil {
		return AgentBootstrapSession{}, ErrAgentRegistrationToken
	}
	if err := validateID(input.ExchangeID); err != nil {
		return AgentBootstrapSession{}, fmt.Errorf("%w: exchange_id must be a UUID", ErrInvalidInput)
	}
	input.Token = strings.TrimSpace(input.Token)
	input.AgentID = strings.TrimSpace(input.AgentID)
	input.ProtocolVersion = strings.TrimSpace(input.ProtocolVersion)
	input.PublicKeyFingerprint = strings.TrimSpace(input.PublicKeyFingerprint)
	if !strings.HasPrefix(input.Token, "kpr_") || len(input.Token) < 40 || input.AgentID == "" || len(input.AgentID) > 120 || input.ProtocolVersion == "" || len(input.PublicKeyFingerprint) < 16 || len(input.PublicKeyFingerprint) > 256 {
		return AgentBootstrapSession{}, fmt.Errorf("%w: token, agent_id, protocol_version and public_key_fingerprint are required", ErrInvalidInput)
	}
	digest := sha256.Sum256([]byte(input.Token))
	tokenHash := hex.EncodeToString(digest[:])
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return AgentBootstrapSession{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, tokenHash); err != nil {
		return AgentBootstrapSession{}, err
	}
	var tokenID, clusterID string
	var expiresAt time.Time
	var usedAt, revokedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT id,cluster_id,expires_at,used_at,revoked_at FROM agent_registration_tokens WHERE token_hash=$1 FOR UPDATE`, tokenHash).Scan(&tokenID, &clusterID, &expiresAt, &usedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		recordRegistrationFailure(ctx, tx, &input, nil, nil, "TOKEN_INVALID")
		_ = tx.Commit(ctx)
		return AgentBootstrapSession{}, ErrAgentRegistrationToken
	}
	if err != nil {
		return AgentBootstrapSession{}, err
	}
	if clusterID != input.ClusterID || revokedAt != nil || time.Now().After(expiresAt) {
		recordRegistrationFailure(ctx, tx, &input, &tokenID, nil, "TOKEN_INVALID")
		_ = tx.Commit(ctx)
		return AgentBootstrapSession{}, ErrAgentRegistrationToken
	}
	if usedAt != nil {
		var existing AgentBootstrapSession
		err = tx.QueryRow(ctx, `SELECT id,cluster_id,exchange_id,agent_id,protocol_version,public_key_fingerprint,status,expires_at,created_at FROM agent_bootstrap_sessions WHERE token_id=$1 AND exchange_id=$2 AND agent_id=$3 AND protocol_version=$4 AND public_key_fingerprint=$5`, tokenID, input.ExchangeID, input.AgentID, input.ProtocolVersion, input.PublicKeyFingerprint).Scan(&existing.ID, &existing.ClusterID, &existing.ExchangeID, &existing.AgentID, &existing.ProtocolVersion, &existing.PublicKeyFingerprint, &existing.Status, &existing.ExpiresAt, &existing.CreatedAt)
		if err == nil {
			if existing.Status=="expired"||existing.Status=="revoked"||time.Now().After(existing.ExpiresAt){_,_=tx.Exec(ctx,`UPDATE agent_bootstrap_sessions SET status='expired',updated_at=now() WHERE id=$1 AND status='pending_certificate'`,existing.ID);recordRegistrationFailure(ctx,tx,&input,&tokenID,&existing.ID,"BOOTSTRAP_SESSION_EXPIRED");_ = tx.Commit(ctx);return AgentBootstrapSession{},ErrAgentRegistrationToken}
			return existing, tx.Commit(ctx)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return AgentBootstrapSession{}, err
		}
		recordRegistrationFailure(ctx, tx, &input, &tokenID, nil, "TOKEN_ALREADY_USED")
		_ = tx.Commit(ctx)
		return AgentBootstrapSession{}, ErrAgentRegistrationToken
	}
	item := AgentBootstrapSession{ID: uuid.NewString(), ClusterID: clusterID, ExchangeID: input.ExchangeID, AgentID: input.AgentID, ProtocolVersion: input.ProtocolVersion, PublicKeyFingerprint: input.PublicKeyFingerprint, Status: "pending_certificate", ExpiresAt: time.Now().UTC().Add(10 * time.Minute)}
	if _, err = tx.Exec(ctx, `UPDATE agent_registration_tokens SET used_at=now(),resource_version=resource_version+1 WHERE id=$1`, tokenID); err != nil {
		return AgentBootstrapSession{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO agent_bootstrap_sessions(id,token_id,cluster_id,exchange_id,agent_id,protocol_version,public_key_fingerprint,status,remote_address,user_agent,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING created_at`, item.ID, tokenID, item.ClusterID, item.ExchangeID, item.AgentID, item.ProtocolVersion, item.PublicKeyFingerprint, item.Status, input.RemoteAddress, input.UserAgent, item.ExpiresAt).Scan(&item.CreatedAt)
	if err != nil {
		return AgentBootstrapSession{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_registration_events(id,cluster_id,token_id,bootstrap_session_id,event_type,result,remote_address,user_agent) VALUES($1,$2,$3,$4,'token.exchange','success',$5,$6)`, uuid.NewString(), clusterID, tokenID, item.ID, input.RemoteAddress, input.UserAgent); err != nil {
		return AgentBootstrapSession{}, err
	}
	return item, tx.Commit(ctx)
}

func recordRegistrationFailure(ctx context.Context, tx pgx.Tx, input *AgentRegistrationExchange, tokenID, sessionID *string, code string) {
	clusterID := any(nil)
	if tokenID != nil {
		clusterID = input.ClusterID
	}
	_, _ = tx.Exec(ctx, `INSERT INTO agent_registration_events(id,cluster_id,token_id,bootstrap_session_id,event_type,result,error_code,remote_address,user_agent) VALUES($1,$2,$3,$4,'token.exchange','failure',$5,$6,$7)`, uuid.NewString(), clusterID, tokenID, sessionID, code, input.RemoteAddress, input.UserAgent)
}
