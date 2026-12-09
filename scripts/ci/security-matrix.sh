#!/usr/bin/env bash
set -euo pipefail

export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"

expect_helm_rejection() {
  local label="$1"
  shift
  if helm template kupilot-security deploy/helm/kubepilot "$@" >/dev/null 2>&1; then
    echo "security matrix expected Helm rejection: $label" >&2
    exit 1
  fi
}

echo "SEC-RUNTIME: production fail-closed configuration"
go test ./internal/config -run 'Test(ProductionRuntime|RuntimeMode|ExpectedMigrationVersion)' -count=1
helm template kupilot-security deploy/helm/kubepilot >/dev/null
expect_helm_rejection dev-principal --set api.authMode=dev
expect_helm_rejection dev-web-auth --set web.runtime.authMode=dev
expect_helm_rejection fake-dns --set scheduler.dnsMode=fake
expect_helm_rejection plaintext-agent-hub --set agentHub.insecureDev=true
expect_helm_rejection missing-bootstrap-subject --set bootstrapAdmin.enabled=true
expect_helm_rejection ambiguous-runtime --set global.runtimeMode=staging

echo "SEC-OIDC: token and tenant membership validation"
go test ./internal/identity -run 'Test(MiddlewareRequiresBearerAndValidMembership|OIDCAuthenticatorValidatesAudienceExpiryAndSignature)' -count=1

echo "SEC-SSE: authenticated replay and bounded JSON input"
go test ./internal/httpserver -run 'Test(OperationEventStreamResumesFromLastEventID|PermissionDeniedUsesStableErrorCode|CreateProjectRejectsUnknownJSONField)' -count=1

echo "SEC-CREDENTIAL: secret references, Vault and sanitized execution"
go test ./internal/secrets -run 'Test(ParseReferenceRejectsAmbiguousAndUnsafePaths|KubernetesBackendReadsOnlyReferencedSecretKey|VaultKV2BackendUsesTokenAndDoesNotExposeItInErrors|ResolverSelectsBackendAndReturnsCredentialBytesOnlyToCaller)' -count=1
go test ./internal/provisioning -run 'Test(BuildRKE2PlanIsStableAndSecretFree|TaskRunnerRetriesSanitizesAndDiscardsOutput|SSHAgentBootstrapInstallerUsesStdinAndFixedCredentialPath)' -count=1

echo "SEC-AGENT: Namespace boundary, payload allowlist and durable replay"
go test ./internal/agentcommands -run 'Test(KubernetesReleaseApplierRejectsUnmanagedNamespaceAndMutableImage|KubernetesExposureApplierRejectsUnmanagedNamespaceAndBadDomain|KubernetesVolumeApplierRejectsUnmanagedNamespaceAndUnknownPayloadFields|ReleaseLogPayloadRejectsUnboundedOrCrossNamespaceInputs|CommandLedgerRejectsUnsafeCommandsDeterministically|KubernetesVolumeApplierDeletesOnlyMatchingOwnedClaim)' -count=1

echo "SEC-LOG: sensitive-line removal and bounded output"
go test ./internal/agentcommands -run 'TestRedactReleaseLogsRemovesSensitiveLinesAndBoundsOutput' -count=1

echo "SEC-TENANT: PostgreSQL tenant isolation, Secret-safe resource sync and governance"
go test -tags=integration ./tests/integration -run 'Test(TenantFoundationIsolationAndDomainEvents|AgentFullResourceSnapshotIsAtomicAndSecretSafe|ProductionGovernanceInvalidatesApprovalAndSeparatesDuties|DynamicVolumeProvisioningPersistsBoundStateWithoutTenantLeakage)' -count=1

echo "KubePilot WP-12 security matrix passed"
