import { runtimeConfig } from "./runtime";

export type User = {
  id: string;
  email: string;
  display_name: string;
  status: string;
};
export type Tenant = { id: string; slug: string; name: string; status: string };
export type Me = {
  user: User;
  tenant: Tenant;
  tenants: Tenant[];
  roles: string[];
};
export type Project = {
  id: string;
  name: string;
  slug: string;
  status: string;
  resource_version: number;
  created_at: string;
  updated_at: string;
};
export type Environment = {
  id: string;
  project_id: string;
  name: string;
  type: "development" | "test" | "staging" | "production";
  status: string;
};
export type Application = {
  id: string;
  project_id: string;
  name: string;
  slug: string;
  workload_kind: string;
  status: string;
};
export type AuditEvent = {
  id: string;
  occurred_at: string;
  action: string;
  resource_type: string;
  result: string;
  request_id: string;
};
export type Member = {
  user_id: string;
  email: string;
  display_name: string;
  status: string;
  roles: string[];
};
export type Permission = { resource: string; action: string };
export type Role = {
  id: string;
  code: string;
  name: string;
  system: boolean;
  resource_version: number;
  permissions: Permission[];
};
export type Artifact = {
  id: string;
  application_id: string;
  image_repository: string;
  image_digest: string;
  display_tag?: string;
  scan_status: string;
  signature_status: string;
  test_status: string;
  created_at: string;
};
export type Release = {
  id: string;
  application_id: string;
  environment_id: string;
  artifact_id: string;
  revision: number;
  strategy: string;
  status: string;
  rollback_of_release_id?: string;
  rollback_target_release_id?: string;
  resource_version: number;
  created_at: string;
};
export type ReleaseObservationResource = {
  kind: string;
  name: string;
  resource_version: string;
  summary: Record<string, unknown>;
  last_seen_at: string;
};
export type ReleaseObservation = {
  release_id: string;
  status: string;
  workload?: ReleaseObservationResource;
  pods: ReleaseObservationResource[];
  events: ReleaseObservationResource[];
  metrics: {
    desired_replicas: number;
    ready_replicas: number;
    pod_count: number;
    ready_pods: number;
    container_restarts: number;
  };
  observed_at?: string;
};
export type ReleaseLogSubmission = {
  id: string;
  release_id: string;
  operation_id: string;
  status: string;
  deadline: string;
};
export type ReleaseLogView = {
  id: string;
  release_id: string;
  operation_id: string;
  status: string;
  pod_name?: string;
  container?: string;
  logs?: string;
  lines: number;
  truncated: boolean;
  collected_at?: string;
  error_code?: string;
};
export type ReleaseWindow = {
  release_id: string;
  start: string;
  end: string;
  governance_checksum: string;
  status: string;
  resource_version: number;
};
export type ReleaseReport = {
  id: string;
  release_id: string;
  result: string;
  stage_results: Record<string, unknown>;
  metrics_delta: Record<string, number>;
  checksum: string;
  checksum_valid: boolean;
  generated_at: string;
};
export type TestVerification = {
  id: string;
  release_id: string;
  verifier_id: string;
  result: "passed" | "failed";
  comment?: string;
  evidence: Record<string, unknown>;
  snapshot_checksum: string;
  expires_at: string;
  created_at: string;
};
export type Approval = {
  id: string;
  release_id: string;
  requested_by: string;
  approver_id?: string;
  status: string;
  decision?: string;
  comment?: string;
  snapshot_checksum: string;
  expires_at: string;
  revoke_reason?: string;
};
export type ResourceRequest = {
  cpu_millis: number;
  memory_bytes: number;
  replicas: number;
};
export type PlacementTarget = {
  id: string;
  environment_id: string;
  region: string;
  capabilities: Record<string, unknown>;
  status: string;
  capacity: ResourceRequest;
  available: ResourceRequest;
  resource_version: number;
};
export type QuotaPolicy = {
  id: string;
  environment_id: string;
  limit: ResourceRequest;
  used: ResourceRequest;
  resource_version: number;
};
export type Exposure = {
  id: string;
  application_id: string;
  environment_id: string;
  type: string;
  protocol: string;
  service_port: number;
  status: string;
};
export type DomainBinding = {
  id: string;
  exposure_id: string;
  fqdn: string;
  domain_type: "managed" | "custom";
  ownership_status: "pending" | "verified" | "failed";
  verification_record_name?: string;
  verification_record_value?: string;
  verified_at?: string;
  status: string;
  dns_status: string;
  tls_status: string;
  gateway_status: string;
  backend_status: string;
  service_name?: string;
  route_name?: string;
  certificate_name?: string;
  last_reconciled_at?: string;
  diagnostics: Record<string, unknown>;
  resource_version: number;
};
export type ExposureStatus = {
  exposure: Exposure;
  domain: DomainBinding;
  operation_id?: string;
};
export type ApplicationVolume = {
  id: string;
  application_id: string;
  environment_id: string;
  name: string;
  type: string;
  capacity_bytes: number;
  requested_capacity_bytes: number;
  observed_capacity_bytes: number;
  expansion_status: "idle" | "expanding" | "succeeded" | "failed";
  detached_at?: string;
  deleted_at?: string;
  access_mode: string;
  mount_path: string;
  storage_profile_id?: string;
  existing_claim?: string;
  retention_policy: string;
  status: string;
  resource_version: number;
};
export type StorageProfile = {
  id: string;
  name: string;
  display_name: string;
  storage_class: string;
  access_modes: ("RWO" | "RWX")[];
  allow_expansion: boolean;
  status: string;
  resource_version: number;
};
export type Cluster = {
  id: string;
  name: string;
  distribution: string;
  kubernetes_version: string;
  region: string;
  status: string;
};
export type AgentRegistrationToken = {
  id: string;
  cluster_id: string;
  label: string;
  expires_at: string;
  used_at?: string;
  revoked_at?: string;
  resource_version: number;
  token?: string;
};
export type AgentConnection = {
  id: string;
  cluster_id: string;
  agent_id: string;
  protocol_version: string;
  status: string;
  last_sequence: number;
  last_heartbeat_at?: string;
  agent_version: string;
  kubernetes_version: string;
};
export type AgentCommand = {
  id: string;
  cluster_id: string;
  agent_id: string;
  operation_id: string;
  type: string;
  status: string;
  delivery_attempts: number;
  deadline: string;
  result?: Record<string, unknown>;
};
export type ClusterResourceSummary = {
  cluster_id: string;
  api_version: string;
  kind: string;
  namespace: string;
  name: string;
  uid: string;
  resource_version: string;
  summary: Record<string, unknown>;
  snapshot_id: string;
  deleted: boolean;
  last_seen_at: string;
};

type Envelope<T> = { data: T; request_id: string };
type ErrorEnvelope = {
  error?: { code?: string; message?: string };
  request_id?: string;
};

const apiBase =
  runtimeConfig().apiBaseURL ||
  import.meta.env.VITE_API_BASE_URL ||
  "http://127.0.0.1:18080/api/v1";
let accessToken = "";
let tenantID = "";

export function setAPIIdentity(token: string, activeTenantID = "") {
  accessToken = token;
  tenantID = activeTenantID;
}

export function setActiveTenant(activeTenantID: string) {
  tenantID = activeTenantID;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`${apiBase}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(accessToken ? { Authorization: `Bearer ${accessToken}` } : {}),
      ...(tenantID ? { "X-Tenant-ID": tenantID } : {}),
      ...init?.headers,
    },
  });
  if (response.status === 204) return undefined as T;
  const body = (await response.json()) as Envelope<T> & ErrorEnvelope;
  if (!response.ok) {
    throw new Error(
      body.error?.message || `请求失败（HTTP ${response.status}）`,
    );
  }
  return body.data;
}

export const api = {
  me: () => request<Me>("/me"),
  projects: () =>
    request<{ items: Project[] }>("/projects").then((data) => data.items),
  createProject: (input: { name: string; slug: string }) =>
    request<Project>("/projects", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  environments: (projectID: string) =>
    request<{ items: Environment[] }>(
      `/projects/${projectID}/environments`,
    ).then((data) => data.items),
  createEnvironment: (
    projectID: string,
    input: { name: string; type: Environment["type"] },
  ) =>
    request<Environment>(`/projects/${projectID}/environments`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  applications: (projectID: string) =>
    request<{ items: Application[] }>(
      `/applications?project_id=${encodeURIComponent(projectID)}`,
    ).then((data) => data.items),
  createApplication: (input: {
    project_id: string;
    name: string;
    slug: string;
    workload_kind: string;
  }) =>
    request<Application>("/applications", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  auditEvents: () =>
    request<{ items: AuditEvent[] }>("/audit-events?limit=8").then(
      (data) => data.items,
    ),
  members: () =>
    request<{ items: Member[] }>("/members").then((data) => data.items),
  roles: () => request<{ items: Role[] }>("/roles").then((data) => data.items),
  createRole: (input: {
    code: string;
    name: string;
    permissions: Permission[];
  }) =>
    request<Role>("/roles", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  bindRole: (input: {
    user_id: string;
    role_id: string;
    project_id?: string;
  }) =>
    request("/role-bindings", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  artifacts: (applicationID: string) =>
    request<{ items: Artifact[] }>(
      `/artifacts?application_id=${encodeURIComponent(applicationID)}`,
    ).then((data) => data.items),
  createArtifact: (input: {
    application_id: string;
    image_repository: string;
    image_digest: string;
    display_tag?: string;
  }) =>
    request<Artifact>("/artifacts", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  releases: (applicationID: string) =>
    request<{ items: Release[] }>(
      `/releases?application_id=${encodeURIComponent(applicationID)}`,
    ).then((data) => data.items),
  releaseObservation: (releaseID: string) =>
    request<ReleaseObservation>(`/releases/${releaseID}/observations`),
  createReleaseLogRequest: (
    releaseID: string,
    input: { pod_name?: string; tail_lines?: number; since_seconds?: number },
  ) =>
    request<ReleaseLogSubmission>(`/releases/${releaseID}/logs`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  releaseLogRequest: (releaseID: string, requestID: string) =>
    request<ReleaseLogView>(`/releases/${releaseID}/logs/${requestID}`),
  setReleaseWindow: (
    releaseID: string,
    resourceVersion: number,
    input: { start: string; end: string },
  ) =>
    request<ReleaseWindow>(`/releases/${releaseID}/window`, {
      method: "PUT",
      headers: {
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": `"${resourceVersion}"`,
      },
      body: JSON.stringify(input),
    }),
  testVerifications: (releaseID: string) =>
    request<{ items: TestVerification[] }>(
      `/releases/${releaseID}/test-verifications`,
    ).then((data) => data.items),
  createTestVerification: (
    releaseID: string,
    input: {
      result: "passed" | "failed";
      comment: string;
      evidence: Record<string, unknown>;
    },
  ) =>
    request<TestVerification>(`/releases/${releaseID}/test-verifications`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  approvals: () =>
    request<{ items: Approval[] }>("/approvals").then((data) => data.items),
  decideApproval: (
    approvalID: string,
    decision: "approved" | "rejected",
    comment: string,
  ) =>
    request<Approval>(`/approvals/${approvalID}/decision`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify({ decision, comment }),
    }),
  createRelease: (input: {
    application_id: string;
    environment_id: string;
    artifact_id: string;
    desired_spec: Record<string, unknown>;
  }) =>
    request<Release>("/releases", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  placementTargets: (environmentID: string, resources: ResourceRequest) =>
    request<{ items: PlacementTarget[] }>(
      `/placement-targets?environment_id=${encodeURIComponent(environmentID)}&cpu_millis=${resources.cpu_millis}&memory_bytes=${resources.memory_bytes}&replicas=${resources.replicas}`,
    ).then((data) => data.items),
  quota: (environmentID: string) =>
    request<QuotaPolicy>(`/quotas/${encodeURIComponent(environmentID)}`),
  releaseAction: (
    releaseID: string,
    action: "submit" | "execute" | "rollback",
  ) =>
    request<Release>(`/releases/${releaseID}/${action}`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  pauseRelease: (releaseID: string, reason: string) =>
    request<Release>(`/releases/${releaseID}/pause`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify({ reason }),
    }),
  resumeRelease: (releaseID: string) =>
    request<Release>(`/releases/${releaseID}/resume`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  completeRelease: (releaseID: string) =>
    request<ReleaseReport>(`/releases/${releaseID}/complete`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  releaseReport: (releaseID: string) =>
    request<ReleaseReport>(`/releases/${releaseID}/report`),
  exposures: (applicationID: string) =>
    request<{ items: Exposure[] }>(
      `/exposures?application_id=${encodeURIComponent(applicationID)}`,
    ).then((data) => data.items),
  createExposure: (input: {
    application_id: string;
    environment_id: string;
    type: "cluster" | "private" | "public";
    protocol: string;
    service_port: number;
    fqdn?: string;
  }) =>
    request<{ exposure: Exposure; domain: DomainBinding }>("/exposures", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  publishExposure: (exposureID: string) =>
    request<{
      exposure: Exposure;
      domain: DomainBinding;
      operation: { id: string; status: string };
    }>(`/exposures/${exposureID}/publish`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  exposureStatus: (exposureID: string) =>
    request<ExposureStatus>(`/exposures/${exposureID}`),
  verifyDomainOwnership: (exposureID: string) =>
    request<DomainBinding>(`/exposures/${exposureID}/domain:verify`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  storageProfiles: (environmentID: string) =>
    request<{ items: StorageProfile[] }>(
      `/storage-profiles?environment_id=${encodeURIComponent(environmentID)}`,
    ).then((data) => data.items),
  volumes: (applicationID: string) =>
    request<{ items: ApplicationVolume[] }>(
      `/volumes?application_id=${encodeURIComponent(applicationID)}`,
    ).then((data) => data.items),
  createVolume: (input: {
    application_id: string;
    environment_id: string;
    name: string;
    capacity_bytes: number;
    access_mode: "RWO" | "RWX";
    mount_path: string;
    type: "dynamic" | "existing";
    storage_profile_id?: string;
    existing_claim?: string;
    retention_policy: "retain" | "delete";
  }) =>
    request<ApplicationVolume>("/volumes", {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify(input),
    }),
  provisionVolume: (volumeID: string) =>
    request<{
      volume: ApplicationVolume;
      operation: { id: string; status: string };
    }>(`/volumes/${volumeID}/provision`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: "{}",
    }),
  expandVolume: (volumeID: string, capacityBytes: number, resourceVersion: number) =>
    request<{
      volume: ApplicationVolume;
      operation: { id: string; status: string };
    }>(`/volumes/${volumeID}/expand`, {
      method: "POST",
      headers: {
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": `"${resourceVersion}"`,
      },
      body: JSON.stringify({ capacity_bytes: capacityBytes }),
    }),
  detachVolume: (volumeID: string, resourceVersion: number) =>
    request<ApplicationVolume>(`/volumes/${volumeID}/detach`, {
      method: "POST",
      headers: {
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": `"${resourceVersion}"`,
      },
      body: "{}",
    }),
  deleteVolume: (volumeID: string, confirmationName: string, resourceVersion: number) =>
    request<{
      volume: ApplicationVolume;
      operation: { id: string; status: string };
    }>(`/volumes/${volumeID}/delete`, {
      method: "POST",
      headers: {
        "Idempotency-Key": crypto.randomUUID(),
        "If-Match": `"${resourceVersion}"`,
      },
      body: JSON.stringify({ confirmation_name: confirmationName }),
    }),
  clusters: () =>
    request<{ items: Cluster[] }>("/ops/clusters").then((data) => data.items),
  registrationTokens: (clusterID: string) =>
    request<{ items: AgentRegistrationToken[] }>(
      `/ops/clusters/${clusterID}/registration-tokens`,
    ).then((data) => data.items),
  agentConnections: (clusterID: string) =>
    request<{ items: AgentConnection[] }>(
      `/ops/clusters/${clusterID}/agents`,
    ).then((data) => data.items),
  agentCommands: (clusterID: string) =>
    request<{ items: AgentCommand[] }>(
      `/ops/clusters/${clusterID}/agent-commands`,
    ).then((data) => data.items),
  clusterResources: (clusterID: string, includeDeleted = false) =>
    request<{ items: ClusterResourceSummary[] }>(
      `/ops/clusters/${clusterID}/resources?include_deleted=${includeDeleted ? "true" : "false"}`,
    ).then((data) => data.items),
  createAgentCommand: (
    clusterID: string,
    agentID: string,
    type: "ping.v1" | "resync.v1",
  ) =>
    request<{
      command: AgentCommand;
      operation: { id: string; status: string };
    }>(`/ops/clusters/${clusterID}/agent-commands`, {
      method: "POST",
      headers: { "Idempotency-Key": crypto.randomUUID() },
      body: JSON.stringify({
        agent_id: agentID,
        type,
        payload: {},
        ttl_seconds: 120,
      }),
    }),
  issueRegistrationToken: (
    clusterID: string,
    input: { label: string; ttl_seconds: number },
  ) =>
    request<AgentRegistrationToken>(
      `/ops/clusters/${clusterID}/registration-tokens`,
      {
        method: "POST",
        headers: { "Idempotency-Key": crypto.randomUUID() },
        body: JSON.stringify(input),
      },
    ),
  revokeRegistrationToken: (clusterID: string, tokenID: string) =>
    request<void>(`/ops/clusters/${clusterID}/registration-tokens/${tokenID}`, {
      method: "DELETE",
      headers: { "Idempotency-Key": crypto.randomUUID() },
    }),
};
