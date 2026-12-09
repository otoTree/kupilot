-- +goose Up
CREATE TABLE IF NOT EXISTS agent_certificates (
    id uuid PRIMARY KEY,
    bootstrap_session_id uuid REFERENCES agent_bootstrap_sessions(id),
    cluster_id uuid NOT NULL REFERENCES clusters(id),
    agent_id text NOT NULL,
    serial_hex text NOT NULL UNIQUE,
    fingerprint_sha256 text NOT NULL UNIQUE,
    certificate_pem text NOT NULL,
    public_key_fingerprint text NOT NULL,
    status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','revoked','expired','superseded')),
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    revoked_at timestamptz,
    revoked_by uuid REFERENCES users(id),
    revocation_reason text NOT NULL DEFAULT '',
    superseded_by uuid REFERENCES agent_certificates(id),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS agent_certificates_one_active_idx ON agent_certificates(cluster_id,agent_id) WHERE status='active';
CREATE INDEX IF NOT EXISTS agent_certificates_expiry_idx ON agent_certificates(status,not_after);

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'agent_certificate',permission FROM roles CROSS JOIN (VALUES ('read'),('revoke')) AS p(permission)
WHERE code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='agent_certificate';
DROP TABLE IF EXISTS agent_certificates;
