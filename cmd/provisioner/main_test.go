package main

import (
	"reflect"
	"testing"

	"github.com/kubepilot/kubepilot/internal/config"
)

func TestProvisioningArtifactEnvironmentOmitsUnconfiguredValues(t *testing.T) {
	cfg := config.Provisioner{
		RKE2ArtifactPath:   "/var/lib/kupilot/artifacts/rke2.tar.gz",
		RKE2ArtifactSHA256: "rke2-checksum",
		K3sArtifactPath:    "",
		K3sArtifactSHA256:  "",
	}
	want := map[string]string{
		"KUPILOT_RKE2_ARTIFACT_PATH":   cfg.RKE2ArtifactPath,
		"KUPILOT_RKE2_ARTIFACT_SHA256": cfg.RKE2ArtifactSHA256,
	}
	if got := provisioningArtifactEnvironment(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected provisioning environment: %#v", got)
	}
}
