-- +goose Up
CREATE TABLE IF NOT EXISTS agent_commands (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id),
    cluster_id uuid NOT NULL REFERENCES clusters(id),
    agent_id text NOT NULL,
    operation_id uuid NOT NULL UNIQUE REFERENCES operations(id),
    requested_by uuid NOT NULL REFERENCES users(id),
    type text NOT NULL,
    namespace text NOT NULL DEFAULT '',
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    expected_resource_version bigint NOT NULL DEFAULT 0,
    status text NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','leased','succeeded','failed','cancelled','expired')),
    delivery_attempts integer NOT NULL DEFAULT 0,
    lease_until timestamptz,
    delivered_at timestamptz,
    deadline timestamptz NOT NULL,
    completed_at timestamptz,
    result jsonb,
    error jsonb,
    resource_version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_commands_delivery_idx ON agent_commands(cluster_id,agent_id,status,created_at);
CREATE TABLE IF NOT EXISTS agent_command_receipts (
    message_id text PRIMARY KEY,
    command_id uuid NOT NULL UNIQUE REFERENCES agent_commands(id),
    status text NOT NULL CHECK(status IN ('succeeded','failed')),
    result jsonb,
    error jsonb,
    received_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'agent_command',permission FROM roles CROSS JOIN (VALUES ('read'),('manage')) AS p(permission)
WHERE code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='agent_command';
DROP TABLE IF EXISTS agent_command_receipts;
DROP TABLE IF EXISTS agent_commands;
