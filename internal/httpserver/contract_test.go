package httpserver

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestImplementedRoutesExistInOpenAPI(t *testing.T) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve contract test source path")
	}
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(sourceFile), "..", "..", "api", "openapi", "kubepilot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	contract := string(contents)
	for _, operationID := range []string{
		"getCurrentUser", "getCurrentTenant", "listProjects", "createProject", "updateProject",
		"listEnvironments", "createEnvironment", "listApplications", "createApplication", "listAuditEvents",
		"getOperation", "cancelOperation", "streamOperationEvents", "listMembers", "listRoles", "createRole", "createRoleBinding",
		"updateEnvironment", "updateApplication", "updateRole", "deleteRoleBinding",
		"listCredentialProfiles", "createCredentialProfile", "listHosts", "createHost", "listClusters", "createCluster", "getProvisioningTask",
		"listArtifacts", "registerArtifact", "listReleases", "createRelease", "submitRelease", "getReleaseObservation", "createReleaseLogRequest", "getReleaseLogRequest", "setReleaseWindow", "listTestVerifications", "createTestVerification", "executeRelease", "pauseRelease", "resumeRelease", "completeRelease", "getReleaseReport", "rollbackRelease",
		"listOperatorPlacementTargets", "createPlacementTarget", "getOperatorQuota", "upsertQuota", "listEligiblePlacementTargets", "getQuota",
		"listExposures", "createExposure", "getExposureStatus", "publishExposure", "verifyDomainOwnership", "listStorageProfiles", "createStorageProfile", "listApplicationVolumes", "createApplicationVolume", "provisionApplicationVolume", "expandApplicationVolume", "detachApplicationVolume", "deleteApplicationVolume",
		"listApprovals", "decideApproval",
		"listAgentRegistrationTokens", "issueAgentRegistrationToken", "revokeAgentRegistrationToken", "exchangeAgentRegistrationToken",
		"issueAgentCertificate", "listAgentCertificates", "revokeAgentCertificate",
		"listAgentConnections",
		"listClusterResourceSummaries",
		"listAgentCommands", "createAgentCommand",
	} {
		if !strings.Contains(contract, "operationId: "+operationID) {
			t.Errorf("OpenAPI is missing operationId %s", operationID)
		}
	}
}
