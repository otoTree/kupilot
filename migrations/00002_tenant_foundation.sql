-- +goose Up
CREATE TABLE IF NOT EXISTS users (
    id uuid PRIMARY KEY,
    idp_subject text NOT NULL UNIQUE,
    email text NOT NULL,
    display_name text NOT NULL,
    status text NOT NULL CHECK (status IN ('active','disabled','pending')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resource_version bigint NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS tenants (
    id uuid PRIMARY KEY,
    slug text NOT NULL UNIQUE,
    name text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending','active','suspended','closed')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resource_version bigint NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS tenant_members (
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    user_id uuid NOT NULL REFERENCES users(id),
    status text NOT NULL CHECK (status IN ('active','disabled','invited')),
    joined_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id)
);

CREATE TABLE IF NOT EXISTS roles (
    id uuid PRIMARY KEY,
    tenant_id uuid REFERENCES tenants(id),
    code text NOT NULL,
    name text NOT NULL,
    system boolean NOT NULL DEFAULT false,
    UNIQUE (tenant_id, code)
);

CREATE TABLE IF NOT EXISTS role_permissions (
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    resource_type text NOT NULL,
    action text NOT NULL,
    PRIMARY KEY (role_id, resource_type, action)
);

CREATE TABLE IF NOT EXISTS role_bindings (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    user_id uuid NOT NULL REFERENCES users(id),
    role_id uuid NOT NULL REFERENCES roles(id),
    project_id uuid,
    environment_id uuid,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS projects (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    name text NOT NULL,
    slug text NOT NULL,
    status text NOT NULL CHECK (status IN ('active','archived')) DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resource_version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    UNIQUE (tenant_id, slug)
);

CREATE TABLE IF NOT EXISTS environments (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    project_id uuid NOT NULL REFERENCES projects(id),
    name text NOT NULL,
    type text NOT NULL CHECK (type IN ('development','test','staging','production')),
    status text NOT NULL CHECK (status IN ('active','maintenance','readonly','unavailable')) DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resource_version bigint NOT NULL DEFAULT 1,
    UNIQUE (project_id, type)
);

CREATE TABLE IF NOT EXISTS applications (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    project_id uuid NOT NULL REFERENCES projects(id),
    name text NOT NULL,
    slug text NOT NULL,
    workload_kind text NOT NULL CHECK (workload_kind IN ('Deployment','StatefulSet','CronJob')) DEFAULT 'Deployment',
    status text NOT NULL CHECK (status IN ('active','disabled','archived')) DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    resource_version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    UNIQUE (project_id, slug)
);

CREATE TABLE IF NOT EXISTS audit_events (
    id uuid PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    tenant_id uuid,
    actor_id uuid,
    actor_type text NOT NULL,
    action text NOT NULL,
    resource_type text NOT NULL,
    resource_id uuid,
    result text NOT NULL,
    request_id text NOT NULL,
    change_summary jsonb NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS projects_tenant_updated_idx ON projects (tenant_id, updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS environments_tenant_project_idx ON environments (tenant_id, project_id);
CREATE INDEX IF NOT EXISTS applications_tenant_project_idx ON applications (tenant_id, project_id, updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS audit_tenant_time_idx ON audit_events (tenant_id, occurred_at DESC);

INSERT INTO users (id, idp_subject, email, display_name, status) VALUES
('00000000-0000-0000-0000-000000000001', 'dev-user', 'dev@kupilot.local', '开发管理员', 'active')
ON CONFLICT (id) DO NOTHING;
INSERT INTO tenants (id, slug, name, status) VALUES
('10000000-0000-0000-0000-000000000001', 'kupilot-demo', 'KubePilot 示例企业', 'active')
ON CONFLICT (id) DO NOTHING;
INSERT INTO tenant_members (tenant_id, user_id, status) VALUES
('10000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001', 'active')
ON CONFLICT DO NOTHING;
INSERT INTO roles (id, tenant_id, code, name, system) VALUES
('20000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000001', 'enterprise_admin', '企业管理员', true)
ON CONFLICT (id) DO NOTHING;
INSERT INTO role_permissions (role_id, resource_type, action) VALUES
('20000000-0000-0000-0000-000000000001', 'project', 'read'),
('20000000-0000-0000-0000-000000000001', 'project', 'create'),
('20000000-0000-0000-0000-000000000001', 'environment', 'read'),
('20000000-0000-0000-0000-000000000001', 'environment', 'manage'),
('20000000-0000-0000-0000-000000000001', 'application', 'read'),
('20000000-0000-0000-0000-000000000001', 'application', 'create')
ON CONFLICT DO NOTHING;
INSERT INTO role_bindings (id, tenant_id, user_id, role_id) VALUES
('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001')
ON CONFLICT (id) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS audit_events;
DROP TABLE IF EXISTS applications;
DROP TABLE IF EXISTS environments;
DROP TABLE IF EXISTS projects;
DROP TABLE IF EXISTS role_bindings;
DROP TABLE IF EXISTS role_permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS tenant_members;
DROP TABLE IF EXISTS tenants;
DROP TABLE IF EXISTS users;

