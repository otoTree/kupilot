package platform

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type BastionProfile struct {
	ID                  string
	Name                string
	Address             string
	SSHPort             int
	Username            string
	CredentialProfileID string
	HostKeyFingerprint  string
}

func (s *Store) GetCredentialProfile(ctx context.Context, principal identity.Principal, id string) (CredentialProfile, error) {
	if err := s.requireAllowed(ctx, principal, "infrastructure", "read"); err != nil {
		return CredentialProfile{}, err
	}
	var profile CredentialProfile
	err := s.DB.QueryRow(ctx, `SELECT id,name,type,secret_ref,status,created_at FROM credential_profiles WHERE id=$1`, id).Scan(&profile.ID, &profile.Name, &profile.Type, &profile.SecretRef, &profile.Status, &profile.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return CredentialProfile{}, ErrNotFound
	}
	return profile, err
}

func (s *Store) GetHost(ctx context.Context, principal identity.Principal, id string) (Host, error) {
	if err := s.requireAllowed(ctx, principal, "host", "read"); err != nil {
		return Host{}, err
	}
	var host Host
	err := s.DB.QueryRow(ctx, `SELECT id,name,address,ssh_port,username,credential_profile_id,bastion_profile_id,COALESCE(host_key_fingerprint,''),COALESCE(os,''),COALESCE(arch,''),region,COALESCE(zone,''),status,COALESCE(last_error,''),resource_version FROM hosts WHERE id=$1`, id).Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.Username, &host.CredentialProfileID, &host.BastionProfileID, &host.HostKeyFingerprint, &host.OS, &host.Arch, &host.Region, &host.Zone, &host.Status, &host.LastError, &host.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Host{}, ErrNotFound
	}
	return host, err
}

func (s *Store) GetBastionProfile(ctx context.Context, principal identity.Principal, id string) (BastionProfile, error) {
	if err := s.requireAllowed(ctx, principal, "infrastructure", "read"); err != nil {
		return BastionProfile{}, err
	}
	var profile BastionProfile
	err := s.DB.QueryRow(ctx, `SELECT id,name,address,ssh_port,username,credential_profile_id,COALESCE(host_key_fingerprint,'') FROM bastion_profiles WHERE id=$1`, id).Scan(&profile.ID, &profile.Name, &profile.Address, &profile.SSHPort, &profile.Username, &profile.CredentialProfileID, &profile.HostKeyFingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return BastionProfile{}, ErrNotFound
	}
	return profile, err
}
