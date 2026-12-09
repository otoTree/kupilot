-- +goose Up
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS rotated_from uuid REFERENCES agent_certificates(id);
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS rotation_request_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS agent_certificates_rotated_from_idx ON agent_certificates(rotated_from) WHERE rotated_from IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS agent_certificates_rotation_request_idx ON agent_certificates(rotation_request_id) WHERE rotation_request_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS agent_certificates_rotation_request_idx;
DROP INDEX IF EXISTS agent_certificates_rotated_from_idx;
ALTER TABLE agent_certificates DROP COLUMN IF EXISTS rotation_request_id;
ALTER TABLE agent_certificates DROP COLUMN IF EXISTS rotated_from;
