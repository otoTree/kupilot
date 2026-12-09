-- +goose Up
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS connection_id uuid;
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS connected_at timestamptz;
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS disconnected_at timestamptz;
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS connection_expires_at timestamptz;
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS agent_version text NOT NULL DEFAULT '';
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS kubernetes_version text NOT NULL DEFAULT '';
ALTER TABLE agent_registrations ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS agent_inbound_messages (
    message_id text PRIMARY KEY,
    cluster_id uuid NOT NULL REFERENCES clusters(id),
    agent_id text NOT NULL,
    connection_id uuid NOT NULL,
    sequence bigint NOT NULL CHECK(sequence >= 0),
    payload_kind text NOT NULL,
    sent_at timestamptz,
    received_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS agent_inbound_messages_sequence_idx
    ON agent_inbound_messages(cluster_id,agent_id,sequence) WHERE sequence > 0;
CREATE INDEX IF NOT EXISTS agent_inbound_messages_received_idx
    ON agent_inbound_messages(cluster_id,agent_id,received_at DESC);

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'agent_connection','read' FROM roles WHERE code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='agent_connection';
DROP TABLE IF EXISTS agent_inbound_messages;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS resource_version;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS kubernetes_version;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS agent_version;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS connection_expires_at;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS disconnected_at;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS connected_at;
ALTER TABLE agent_registrations DROP COLUMN IF EXISTS connection_id;
