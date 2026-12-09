-- +goose Up
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at timestamptz;
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS authz_version bigint NOT NULL DEFAULT 1;
ALTER TABLE roles ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;
ALTER TABLE roles ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE roles ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

CREATE TABLE IF NOT EXISTS idempotency_records (
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    operation text NOT NULL,
    idempotency_key text NOT NULL,
    request_hash text NOT NULL,
    response_status integer,
    response_body jsonb,
    resource_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    PRIMARY KEY (tenant_id, operation, idempotency_key)
);

CREATE TABLE IF NOT EXISTS operation_events (
    operation_id uuid NOT NULL REFERENCES operations(id) ON DELETE CASCADE,
    sequence bigint NOT NULL,
    status text NOT NULL,
    progress integer NOT NULL CHECK (progress BETWEEN 0 AND 100),
    message text NOT NULL DEFAULT '',
    data jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (operation_id, sequence)
);
CREATE INDEX IF NOT EXISTS operation_events_created_idx ON operation_events (operation_id, created_at);

CREATE UNIQUE INDEX IF NOT EXISTS role_bindings_scope_unique_idx ON role_bindings (
    tenant_id, user_id, role_id, COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(environment_id, '00000000-0000-0000-0000-000000000000'::uuid)
);

INSERT INTO role_permissions(role_id, resource_type, action) VALUES
('20000000-0000-0000-0000-000000000001', 'project', 'update'),
('20000000-0000-0000-0000-000000000001', 'application', 'update'),
('20000000-0000-0000-0000-000000000001', 'operation', 'read'),
('20000000-0000-0000-0000-000000000001', 'operation', 'cancel')
ON CONFLICT DO NOTHING;

-- +goose Down
DROP INDEX IF EXISTS role_bindings_scope_unique_idx;
DROP TABLE IF EXISTS operation_events;
DROP TABLE IF EXISTS idempotency_records;
ALTER TABLE roles DROP COLUMN IF EXISTS updated_at;
ALTER TABLE roles DROP COLUMN IF EXISTS created_at;
ALTER TABLE roles DROP COLUMN IF EXISTS resource_version;
ALTER TABLE tenants DROP COLUMN IF EXISTS authz_version;
ALTER TABLE users DROP COLUMN IF EXISTS last_login_at;
