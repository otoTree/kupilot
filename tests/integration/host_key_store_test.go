//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
	"github.com/kubepilot/kubepilot/internal/provisioning"
)

func TestPostgresHostKeyStorePinsFirstFingerprintAndBlocksChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool}
	credentialID := uuid.NewString()
	bastionCredentialID := uuid.NewString()
	bastionID := uuid.NewString()
	hostID := uuid.NewString()
	address := "127.0.0.1"
	port := 22440 + int(time.Now().UnixNano()%1000)
	if _, err := pool.Exec(ctx, `INSERT INTO credential_profiles(id,name,type,secret_ref) VALUES($1,$2,'password','k8s://platform/test#password')`, credentialID, "host-key-"+hostID[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO credential_profiles(id,name,type,secret_ref) VALUES($1,$2,'private_key','vault://secret/bastion#key')`, bastionCredentialID, "bastion-"+hostID[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bastion_profiles(id,name,address,ssh_port,username,credential_profile_id) VALUES($1,$2,'10.0.0.2',22,'jump',$3)`, bastionID, "bastion-"+hostID[:8], bastionCredentialID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hosts(id,name,address,ssh_port,username,credential_profile_id,bastion_profile_id,region,status) VALUES($1,$2,$3,$4,'tester',$5,$6,'integration','unknown')`, hostID, "host-key-"+hostID[:8], address, port, credentialID, bastionID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM hosts WHERE id=$1`, hostID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM bastion_profiles WHERE id=$1`, bastionID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM credential_profiles WHERE id=$1`, bastionCredentialID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM credential_profiles WHERE id=$1`, credentialID)
	}()
	endpoint := net.JoinHostPort(address, fmt.Sprint(port))
	if current, err := store.Get(ctx, endpoint); err != nil || current != "" {
		t.Fatalf("new Host key was not empty: %q %v", current, err)
	}
	if err := store.Pin(ctx, endpoint, "SHA256:first"); err != nil {
		t.Fatal(err)
	}
	if current, err := store.Get(ctx, endpoint); err != nil || current != "SHA256:first" {
		t.Fatalf("pinned Host key was not persisted: %q %v", current, err)
	}
	if err := store.Pin(ctx, endpoint, "SHA256:first"); err != nil {
		t.Fatalf("idempotent Host key pin failed: %v", err)
	}
	if err := store.Pin(ctx, endpoint, "SHA256:changed"); !errors.Is(err, platform.ErrHostKeyChanged) {
		t.Fatalf("changed Host key was not blocked: %v", err)
	}
	var resourceVersion int64
	if err := pool.QueryRow(ctx, `SELECT resource_version FROM hosts WHERE id=$1`, hostID).Scan(&resourceVersion); err != nil {
		t.Fatal(err)
	}
	if resourceVersion != 2 {
		t.Fatalf("Host resource version did not advance exactly once: %d", resourceVersion)
	}
	executor := provisioning.SSHExecutor{Store: store, Runner: providers.NewFakeSSHRunner()}
	target, err := executor.Target(ctx, identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}, hostID)
	if err != nil {
		t.Fatal(err)
	}
	if target.CredentialRef != "k8s://platform/test#password" || target.CredentialType != "password" || target.Bastion == nil || target.Bastion.CredentialRef != "vault://secret/bastion#key" || target.Bastion.CredentialType != "private_key" {
		t.Fatalf("Provisioner target leaked or lost credential references: %+v", target)
	}
	if target.Address != address || target.BastionRef != bastionID {
		t.Fatalf("Provisioner target host/bastion mapping mismatch: %+v", target)
	}
}
