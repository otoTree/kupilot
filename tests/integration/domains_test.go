//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestMVPDomainVerticalSlice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	suffix := uuid.NewString()[:8]
	credential, err := store.CreateCredentialProfile(ctx, principal, "integration-credential-"+suffix, "private_key", "kubernetes://kupilot-system/ssh-"+suffix, testCommand("domain-credential"))
	if err != nil {
		t.Fatal(err)
	}
	host, err := store.CreateHost(ctx, principal, platform.Host{Name: "integration-host-" + suffix, Address: "host-" + suffix + ".example.test", Username: "root", CredentialProfileID: credential.ID, Region: "cn-test"}, testCommand("domain-host"))
	if err != nil {
		t.Fatal(err)
	}
	cluster, operation, err := store.CreateCluster(ctx, principal, platform.Cluster{Name: "integration-cluster-" + suffix, Distribution: "rke2", KubernetesVersion: "v1.32.0+rke2r1", Region: "cn-test"}, []string{host.ID}, testCommand("domain-cluster"))
	if err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, principal, "领域集成测试", "domain-"+suffix, testCommand("domain-project"))
	if err != nil {
		t.Fatal(err)
	}
	environment, err := store.CreateEnvironment(ctx, principal, project.ID, "测试环境", "test", testCommand("domain-environment"))
	if err != nil {
		t.Fatal(err)
	}
	application, err := store.CreateApplication(ctx, principal, project.ID, "领域应用", "domain-app-"+suffix, "Deployment", testCommand("domain-application"))
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := store.CreateArtifact(ctx, principal, platform.Artifact{ApplicationID: application.ID, ImageRepository: "registry.local/domain-app", ImageDigest: "sha256:" + strings.Repeat("0", 64)}, testCommand("domain-artifact"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := store.CreateRelease(ctx, principal, platform.Release{ApplicationID: application.ID, EnvironmentID: environment.ID, ArtifactID: artifact.ID, DesiredSpec: []byte(`{"replicas":1}`)}, testCommand("domain-release"))
	if err != nil {
		t.Fatal(err)
	}
	if release.Status != "draft" {
		t.Fatalf("unexpected release status %s", release.Status)
	}
	submitted, err := store.TransitionRelease(ctx, principal, release.ID, "submit", testCommand("domain-submit"))
	if err != nil {
		t.Fatal(err)
	}
	if submitted.Status != "ready" {
		t.Fatalf("test release should not require production approval: %+v", submitted)
	}
	exposure, domain, err := store.CreateExposure(ctx, principal, platform.Exposure{ApplicationID: application.ID, EnvironmentID: environment.ID, Type: "public", Protocol: "https", ServicePort: 8080}, "app-"+suffix+".example.test", testCommand("domain-exposure"))
	if err != nil {
		t.Fatal(err)
	}
	if exposure.ID == "" || domain.DNSStatus != "pending" {
		t.Fatalf("unexpected exposure result: %+v %+v", exposure, domain)
	}
	volume, err := store.CreateVolume(ctx, principal, platform.ApplicationVolume{ApplicationID: application.ID, EnvironmentID: environment.ID, Name: "data", Type: "existing", CapacityBytes: 1 << 30, AccessMode: "RWO", MountPath: "/data", ExistingClaim: "domain-existing", RetentionPolicy: "retain"}, testCommand("domain-volume"))
	if err != nil {
		t.Fatal(err)
	}
	if volume.Status != "pending" {
		t.Fatalf("unexpected volume status %s", volume.Status)
	}
	if items, err := store.ListArtifacts(ctx, principal, application.ID); err != nil || len(items) != 1 {
		t.Fatalf("artifact list failed: %+v %v", items, err)
	}
	if items, err := store.ListReleases(ctx, principal, application.ID); err != nil || len(items) != 1 {
		t.Fatalf("release list failed: %+v %v", items, err)
	}
	if items, err := store.ListExposures(ctx, principal, application.ID); err != nil || len(items) != 1 {
		t.Fatalf("exposure list failed: %+v %v", items, err)
	}
	if items, err := store.ListVolumes(ctx, principal, application.ID, environment.ID); err != nil || len(items) != 1 {
		t.Fatalf("volume list failed: %+v %v", items, err)
	}

	_, _ = pool.Exec(ctx, `DELETE FROM application_volumes WHERE id=$1`, volume.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM domain_bindings WHERE exposure_id=$1`, exposure.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM exposures WHERE id=$1`, exposure.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM approvals WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, application.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM release_snapshots WHERE release_id IN (SELECT id FROM releases WHERE application_id=$1)`, application.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM releases WHERE application_id=$1`, application.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM artifacts WHERE id=$1`, artifact.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE resource_id IN ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, credential.ID, host.ID, cluster.ID, project.ID, environment.ID, application.ID, release.ID, exposure.ID, volume.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM outbox_events WHERE aggregate_id IN ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, credential.ID, host.ID, cluster.ID, project.ID, environment.ID, application.ID, release.ID, exposure.ID, volume.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM provisioning_tasks WHERE cluster_id=$1`, cluster.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM operation_events WHERE operation_id=$1`, operation.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM operations WHERE id=$1`, operation.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM cluster_hosts WHERE cluster_id=$1`, cluster.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM clusters WHERE id=$1`, cluster.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM hosts WHERE id=$1`, host.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM credential_profiles WHERE id=$1`, credential.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM applications WHERE id=$1`, application.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM environments WHERE id=$1`, environment.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM projects WHERE id=$1`, project.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM idempotency_records WHERE idempotency_key LIKE 'integration-domain-%'`)
}
