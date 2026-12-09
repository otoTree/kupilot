package platform

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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

func (s *Store) createDomainBinding(ctx context.Context, tx pgx.Tx, exposureID, applicationSlug, requestedFQDN string) (DomainBinding, error) {
	domain := DomainBinding{ID: uuid.NewString(), ExposureID: exposureID, Status: "draft", DNSStatus: "pending", TLSStatus: "pending", GatewayStatus: "pending", BackendStatus: "pending"}
	requestedFQDN = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(requestedFQDN), "."))
	if requestedFQDN == "" {
		suffix := strings.ToLower(strings.Trim(strings.TrimSpace(s.ManagedDomainSuffix), "."))
		if suffix == "" {
			suffix = "apps.kupilot.test"
		}
		domain.FQDN = fmt.Sprintf("%s-%s.%s", applicationSlug, strings.ReplaceAll(exposureID[:8], "-", ""), suffix)
		domain.DomainType = "managed"
		domain.OwnershipStatus = "verified"
		now := time.Now().UTC()
		domain.VerifiedAt = &now
	} else {
		domain.FQDN = requestedFQDN
		domain.DomainType = "custom"
		domain.OwnershipStatus = "pending"
		domain.VerificationName = "_kubepilot-challenge." + requestedFQDN
		domain.VerificationValue = domainVerificationValue(domain.ID)
	}
	if len(domain.FQDN) > 253 || !fqdnPattern.MatchString(domain.FQDN) {
		return DomainBinding{}, fmt.Errorf("%w: invalid public domain", ErrInvalidInput)
	}
	tokenHash := ""
	if domain.VerificationValue != "" {
		tokenHash = hashDomainVerificationValue(domain.VerificationValue)
	}
	err := tx.QueryRow(ctx, `INSERT INTO domain_bindings(id,exposure_id,fqdn,ownership_token_hash,domain_type,ownership_status,verification_record_name,verified_at,status,dns_status,tls_status,gateway_status,backend_status)
		VALUES($1,$2,$3,NULLIF($4,''),$5,$6,NULLIF($7,''),$8,'draft','pending','pending','pending','pending')
		RETURNING id,exposure_id,fqdn,domain_type,ownership_status,COALESCE(verification_record_name,''),verified_at,status,dns_status,tls_status,gateway_status,backend_status,diagnostics,resource_version`,
		domain.ID, domain.ExposureID, domain.FQDN, tokenHash, domain.DomainType, domain.OwnershipStatus, domain.VerificationName, domain.VerifiedAt).
		Scan(&domain.ID, &domain.ExposureID, &domain.FQDN, &domain.DomainType, &domain.OwnershipStatus, &domain.VerificationName, &domain.VerifiedAt, &domain.Status, &domain.DNSStatus, &domain.TLSStatus, &domain.GatewayStatus, &domain.BackendStatus, &domain.Diagnostics, &domain.ResourceVersion)
	return domain, err
}

func (s *Store) VerifyDomainOwnership(ctx context.Context, principal identity.Principal, exposureID string, cmd Command) (DomainBinding, error) {
	if err := s.requireAllowed(ctx, principal, "exposure", "manage"); err != nil {
		return DomainBinding{}, err
	}
	if validateID(exposureID) != nil {
		return DomainBinding{}, ErrInvalidInput
	}
	var domain DomainBinding
	var expectedHash string
	err := s.DB.QueryRow(ctx, `SELECT db.id,db.exposure_id,db.fqdn,db.domain_type,db.ownership_status,COALESCE(db.verification_record_name,''),COALESCE(db.ownership_token_hash,''),db.verified_at,db.status,db.dns_status,db.tls_status,db.gateway_status,db.backend_status,COALESCE(db.service_name,''),COALESCE(db.route_name,''),db.diagnostics,db.resource_version
		FROM domain_bindings db JOIN exposures e ON e.id=db.exposure_id WHERE e.id=$1 AND e.tenant_id=$2`, exposureID, principal.TenantID).
		Scan(&domain.ID, &domain.ExposureID, &domain.FQDN, &domain.DomainType, &domain.OwnershipStatus, &domain.VerificationName, &expectedHash, &domain.VerifiedAt, &domain.Status, &domain.DNSStatus, &domain.TLSStatus, &domain.GatewayStatus, &domain.BackendStatus, &domain.ServiceName, &domain.RouteName, &domain.Diagnostics, &domain.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return DomainBinding{}, ErrNotFound
	}
	if err != nil {
		return DomainBinding{}, err
	}
	domain.VerificationValue = domainVerificationValue(domain.ID)
	if domain.OwnershipStatus != "verified" {
		if domain.DomainType != "custom" || s.DNS == nil {
			return DomainBinding{}, fmt.Errorf("%w: DNS ownership verification provider is unavailable", ErrConflict)
		}
		records, lookupErr := s.DNS.Lookup(ctx, domain.VerificationName, "TXT")
		if lookupErr != nil {
			return DomainBinding{}, fmt.Errorf("lookup domain ownership TXT: %w", lookupErr)
		}
		matched := false
		for _, record := range records {
			candidate := strings.Trim(strings.TrimSpace(record.Value), `"`)
			candidateHash := hashDomainVerificationValue(candidate)
			if len(candidateHash) == len(expectedHash) && subtle.ConstantTimeCompare([]byte(candidateHash), []byte(expectedHash)) == 1 {
				matched = true
				break
			}
		}
		if !matched {
			return DomainBinding{}, fmt.Errorf("%w: expected TXT ownership record was not found", ErrConflict)
		}
	}

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return DomainBinding{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "domain.verify:"+exposureID, cmd)
	if err != nil {
		return DomainBinding{}, err
	}
	if replay != nil {
		if err = json.Unmarshal(replay, &domain); err != nil {
			return DomainBinding{}, err
		}
		return domain, nil
	}
	err = tx.QueryRow(ctx, `UPDATE domain_bindings db SET ownership_status='verified',verified_at=COALESCE(db.verified_at,now()),updated_at=now(),resource_version=db.resource_version+1
		FROM exposures e WHERE db.exposure_id=e.id AND e.id=$1 AND e.tenant_id=$2
		RETURNING db.id,db.exposure_id,db.fqdn,db.domain_type,db.ownership_status,COALESCE(db.verification_record_name,''),db.verified_at,db.status,db.dns_status,db.tls_status,db.gateway_status,db.backend_status,COALESCE(db.service_name,''),COALESCE(db.route_name,''),db.diagnostics,db.resource_version`, exposureID, principal.TenantID).
		Scan(&domain.ID, &domain.ExposureID, &domain.FQDN, &domain.DomainType, &domain.OwnershipStatus, &domain.VerificationName, &domain.VerifiedAt, &domain.Status, &domain.DNSStatus, &domain.TLSStatus, &domain.GatewayStatus, &domain.BackendStatus, &domain.ServiceName, &domain.RouteName, &domain.Diagnostics, &domain.ResourceVersion)
	if err != nil {
		return DomainBinding{}, err
	}
	domain.VerificationValue = domainVerificationValue(domain.ID)
	if err = writeAuditAndOutbox(ctx, tx, principal, "domain.verify", "domain_binding", domain.ID, cmd, map[string]any{"exposure_id": exposureID, "fqdn": domain.FQDN}); err != nil {
		return DomainBinding{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "domain.verify:"+exposureID, cmd, 200, domain.ID, domain); err != nil {
		return DomainBinding{}, err
	}
	return domain, tx.Commit(ctx)
}

func domainVerificationValue(domainID string) string {
	return "kubepilot-verification=" + domainID
}

func hashDomainVerificationValue(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
