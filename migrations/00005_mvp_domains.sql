-- +goose Up
CREATE TABLE IF NOT EXISTS credential_profiles (
    id uuid PRIMARY KEY, name text NOT NULL, type text NOT NULL CHECK(type IN ('password','private_key','platform_key','vault')),
    secret_ref text NOT NULL, status text NOT NULL DEFAULT 'active', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS bastion_profiles (
    id uuid PRIMARY KEY, name text NOT NULL, address text NOT NULL, ssh_port integer NOT NULL DEFAULT 22,
    username text NOT NULL, credential_profile_id uuid NOT NULL REFERENCES credential_profiles(id), host_key_fingerprint text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS hosts (
    id uuid PRIMARY KEY, name text NOT NULL, address text NOT NULL, ssh_port integer NOT NULL DEFAULT 22, username text NOT NULL,
    credential_profile_id uuid NOT NULL REFERENCES credential_profiles(id), bastion_profile_id uuid REFERENCES bastion_profiles(id),
    host_key_fingerprint text, os text, arch text, region text NOT NULL, zone text, status text NOT NULL DEFAULT 'unknown',
    last_error text, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), resource_version bigint NOT NULL DEFAULT 1,
    UNIQUE(address,ssh_port)
);
CREATE TABLE IF NOT EXISTS clusters (
    id uuid PRIMARY KEY, name text NOT NULL UNIQUE, distribution text NOT NULL CHECK(distribution IN ('rke2','k3s','external')),
    kubernetes_version text NOT NULL, region text NOT NULL, status text NOT NULL DEFAULT 'provisioning', agent_id text,
    health_summary jsonb NOT NULL DEFAULT '{}'::jsonb, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), resource_version bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS cluster_hosts (
    cluster_id uuid NOT NULL REFERENCES clusters(id), host_id uuid NOT NULL REFERENCES hosts(id), role text NOT NULL CHECK(role IN ('server','worker')),
    status text NOT NULL DEFAULT 'pending', PRIMARY KEY(cluster_id,host_id)
);
CREATE TABLE IF NOT EXISTS provisioning_tasks (
    id uuid PRIMARY KEY, cluster_id uuid NOT NULL REFERENCES clusters(id), operation_id uuid NOT NULL REFERENCES operations(id),
    type text NOT NULL, status text NOT NULL DEFAULT 'pending', input_hash text NOT NULL, current_step integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS provisioning_steps (
    id uuid PRIMARY KEY, task_id uuid NOT NULL REFERENCES provisioning_tasks(id) ON DELETE CASCADE, host_id uuid REFERENCES hosts(id),
    step_order integer NOT NULL, name text NOT NULL, status text NOT NULL DEFAULT 'pending', attempt integer NOT NULL DEFAULT 0,
    sanitized_log_ref text, error_code text, error_message text, started_at timestamptz, finished_at timestamptz, UNIQUE(task_id,step_order,host_id)
);
CREATE TABLE IF NOT EXISTS agent_registration_tokens (
    id uuid PRIMARY KEY, cluster_id uuid NOT NULL REFERENCES clusters(id), token_hash text NOT NULL UNIQUE, expires_at timestamptz NOT NULL,
    used_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS agent_registrations (
    id uuid PRIMARY KEY, cluster_id uuid NOT NULL UNIQUE REFERENCES clusters(id), agent_id text NOT NULL UNIQUE, protocol_version text NOT NULL,
    certificate_serial text NOT NULL, status text NOT NULL DEFAULT 'connected', capabilities jsonb NOT NULL DEFAULT '{}'::jsonb,
    last_sequence bigint NOT NULL DEFAULT 0, last_heartbeat_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS cluster_resource_summaries (
    cluster_id uuid NOT NULL REFERENCES clusters(id), api_version text NOT NULL, kind text NOT NULL, namespace text NOT NULL DEFAULT '', name text NOT NULL,
    uid text NOT NULL, resource_version text NOT NULL, summary jsonb NOT NULL, last_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(cluster_id,api_version,kind,namespace,name)
);

CREATE TABLE IF NOT EXISTS artifacts (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), application_id uuid NOT NULL REFERENCES applications(id),
    image_repository text NOT NULL, image_digest text NOT NULL CHECK(image_digest LIKE 'sha256:%'), display_tag text, commit_sha text,
    scan_status text NOT NULL DEFAULT 'pending', signature_status text NOT NULL DEFAULT 'pending', test_status text NOT NULL DEFAULT 'pending',
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(application_id,image_digest)
);
CREATE TABLE IF NOT EXISTS placement_targets (
    id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id), cluster_id uuid NOT NULL REFERENCES clusters(id),
    region text NOT NULL, capabilities jsonb NOT NULL DEFAULT '{}'::jsonb, status text NOT NULL DEFAULT 'available', UNIQUE(environment_id,cluster_id)
);
CREATE TABLE IF NOT EXISTS quota_policies (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), environment_id uuid REFERENCES environments(id),
    cpu_millis bigint NOT NULL, memory_bytes bigint NOT NULL, replicas integer NOT NULL, resource_version bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS placement_reservations (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), target_id uuid NOT NULL REFERENCES placement_targets(id),
    resources jsonb NOT NULL, status text NOT NULL DEFAULT 'reserved', expires_at timestamptz NOT NULL, committed_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS releases (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), application_id uuid NOT NULL REFERENCES applications(id),
    environment_id uuid NOT NULL REFERENCES environments(id), artifact_id uuid NOT NULL REFERENCES artifacts(id), revision bigint NOT NULL,
    strategy text NOT NULL DEFAULT 'rolling', status text NOT NULL DEFAULT 'draft', requested_by uuid NOT NULL REFERENCES users(id),
    reservation_id uuid REFERENCES placement_reservations(id), rollback_of_release_id uuid REFERENCES releases(id), desired_spec jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure_code text, failure_message text, submitted_at timestamptz, approved_at timestamptz, started_at timestamptz, finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), resource_version bigint NOT NULL DEFAULT 1,
    UNIQUE(application_id,environment_id,revision)
);
CREATE TABLE IF NOT EXISTS release_snapshots (
    release_id uuid PRIMARY KEY REFERENCES releases(id), manifest jsonb NOT NULL, image_digest text NOT NULL, config_refs jsonb NOT NULL DEFAULT '[]'::jsonb,
    checksum text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS test_verifications (
    id uuid PRIMARY KEY, release_id uuid NOT NULL REFERENCES releases(id), verifier_id uuid NOT NULL REFERENCES users(id), result text NOT NULL CHECK(result IN ('passed','failed')),
    comment text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS approvals (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), release_id uuid NOT NULL REFERENCES releases(id), requested_by uuid NOT NULL REFERENCES users(id),
    approver_id uuid REFERENCES users(id), status text NOT NULL DEFAULT 'pending', decision text, comment text, expires_at timestamptz NOT NULL,
    decided_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(release_id,status)
);
CREATE TABLE IF NOT EXISTS release_reports (
    id uuid PRIMARY KEY, release_id uuid NOT NULL UNIQUE REFERENCES releases(id), result text NOT NULL, stage_results jsonb NOT NULL,
    metrics_delta jsonb NOT NULL DEFAULT '{}'::jsonb, checksum text NOT NULL, generated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS workload_refs (
    application_id uuid NOT NULL REFERENCES applications(id), environment_id uuid NOT NULL REFERENCES environments(id), cluster_id uuid NOT NULL REFERENCES clusters(id),
    namespace text NOT NULL, api_version text NOT NULL, kind text NOT NULL, name text NOT NULL, uid text, resource_version text, last_seen_at timestamptz,
    PRIMARY KEY(application_id,environment_id)
);

CREATE TABLE IF NOT EXISTS exposures (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), application_id uuid NOT NULL REFERENCES applications(id), environment_id uuid NOT NULL REFERENCES environments(id),
    type text NOT NULL CHECK(type IN ('cluster','private','public')), protocol text NOT NULL, service_port integer NOT NULL,
    status text NOT NULL DEFAULT 'draft', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), resource_version bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS domain_bindings (
    id uuid PRIMARY KEY, exposure_id uuid NOT NULL REFERENCES exposures(id), fqdn text NOT NULL UNIQUE, ownership_token_hash text,
    status text NOT NULL DEFAULT 'draft', dns_status text NOT NULL DEFAULT 'pending', tls_status text NOT NULL DEFAULT 'pending',
    gateway_status text NOT NULL DEFAULT 'pending', backend_status text NOT NULL DEFAULT 'pending', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS certificates (
    id uuid PRIMARY KEY, domain_binding_id uuid NOT NULL UNIQUE REFERENCES domain_bindings(id), issuer text NOT NULL, secret_ref text,
    status text NOT NULL DEFAULT 'pending', expires_at timestamptz, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS storage_profiles (
    id uuid PRIMARY KEY, name text NOT NULL UNIQUE, display_name text NOT NULL, access_modes text[] NOT NULL,
    capabilities jsonb NOT NULL DEFAULT '{}'::jsonb, status text NOT NULL DEFAULT 'active'
);
CREATE TABLE IF NOT EXISTS application_volumes (
    id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id), application_id uuid NOT NULL REFERENCES applications(id), environment_id uuid NOT NULL REFERENCES environments(id),
    name text NOT NULL, type text NOT NULL CHECK(type IN ('dynamic','existing')), capacity_bytes bigint NOT NULL, access_mode text NOT NULL,
    mount_path text NOT NULL, storage_profile_id uuid REFERENCES storage_profiles(id), existing_claim text, retention_policy text NOT NULL DEFAULT 'retain',
    status text NOT NULL DEFAULT 'pending', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), resource_version bigint NOT NULL DEFAULT 1,
    UNIQUE(application_id,environment_id,name)
);
CREATE TABLE IF NOT EXISTS volume_bindings (
    volume_id uuid PRIMARY KEY REFERENCES application_volumes(id), cluster_id uuid NOT NULL REFERENCES clusters(id), namespace text NOT NULL,
    pvc_name text NOT NULL, pv_uid text, status text NOT NULL DEFAULT 'pending', last_seen_at timestamptz
);

CREATE INDEX IF NOT EXISTS releases_tenant_status_idx ON releases(tenant_id,status,updated_at DESC);
CREATE INDEX IF NOT EXISTS audit_resource_idx ON audit_events(tenant_id,resource_type,resource_id);

-- +goose Down
DROP TABLE IF EXISTS volume_bindings,application_volumes,storage_profiles,certificates,domain_bindings,exposures CASCADE;
DROP TABLE IF EXISTS workload_refs,release_reports,approvals,test_verifications,release_snapshots,releases,placement_reservations,quota_policies,placement_targets,artifacts CASCADE;
DROP TABLE IF EXISTS cluster_resource_summaries,agent_registrations,agent_registration_tokens,provisioning_steps,provisioning_tasks,cluster_hosts,clusters,hosts,bastion_profiles,credential_profiles CASCADE;
