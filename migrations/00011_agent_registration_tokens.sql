-- +goose Up
ALTER TABLE agent_registration_tokens ADD COLUMN IF NOT EXISTS created_by uuid REFERENCES users(id);
ALTER TABLE agent_registration_tokens ADD COLUMN IF NOT EXISTS label text NOT NULL DEFAULT '';
ALTER TABLE agent_registration_tokens ADD COLUMN IF NOT EXISTS revoked_at timestamptz;
ALTER TABLE agent_registration_tokens ADD COLUMN IF NOT EXISTS revoked_by uuid REFERENCES users(id);
ALTER TABLE agent_registration_tokens ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS agent_bootstrap_sessions (
    id uuid PRIMARY KEY,
    token_id uuid NOT NULL UNIQUE REFERENCES agent_registration_tokens(id),
    cluster_id uuid NOT NULL REFERENCES clusters(id),
    exchange_id uuid NOT NULL UNIQUE,
    agent_id text NOT NULL,
    protocol_version text NOT NULL,
    public_key_fingerprint text NOT NULL,
    status text NOT NULL DEFAULT 'pending_certificate' CHECK(status IN ('pending_certificate','certificate_issued','expired','revoked')),
    remote_address text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_bootstrap_sessions_cluster_idx ON agent_bootstrap_sessions(cluster_id,created_at DESC);

CREATE TABLE IF NOT EXISTS agent_registration_events (
    id uuid PRIMARY KEY,
    cluster_id uuid REFERENCES clusters(id),
    token_id uuid REFERENCES agent_registration_tokens(id),
    bootstrap_session_id uuid REFERENCES agent_bootstrap_sessions(id),
    event_type text NOT NULL,
    result text NOT NULL CHECK(result IN ('success','failure')),
    error_code text NOT NULL DEFAULT '',
    remote_address text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_registration_events_cluster_idx ON agent_registration_events(cluster_id,occurred_at DESC);

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'agent_registration',permission FROM roles CROSS JOIN (VALUES ('read'),('manage')) AS p(permission)
WHERE code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='agent_registration';
DROP TABLE IF EXISTS agent_registration_events;
DROP TABLE IF EXISTS agent_bootstrap_sessions;
ALTER TABLE agent_registration_tokens DROP COLUMN IF EXISTS resource_version;
ALTER TABLE agent_registration_tokens DROP COLUMN IF EXISTS revoked_by;
ALTER TABLE agent_registration_tokens DROP COLUMN IF EXISTS revoked_at;
ALTER TABLE agent_registration_tokens DROP COLUMN IF EXISTS label;
ALTER TABLE agent_registration_tokens DROP COLUMN IF EXISTS created_by;
