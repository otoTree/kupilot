-- +goose Up
ALTER TABLE releases ADD COLUMN IF NOT EXISTS execution_requested_by uuid REFERENCES users(id);
ALTER TABLE releases ADD COLUMN IF NOT EXISTS worker_owner text;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS worker_lease_expires_at timestamptz;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS worker_lease_generation bigint NOT NULL DEFAULT 0;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS worker_attempts integer NOT NULL DEFAULT 0;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS command_id uuid REFERENCES agent_commands(id);
ALTER TABLE releases ADD COLUMN IF NOT EXISTS last_worker_error text;

CREATE UNIQUE INDEX IF NOT EXISTS releases_command_uidx ON releases(command_id) WHERE command_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS releases_worker_queue_idx
ON releases(status,created_at) WHERE status='deploying' AND command_id IS NULL;

-- +goose Down
DROP INDEX IF EXISTS releases_worker_queue_idx;
DROP INDEX IF EXISTS releases_command_uidx;
ALTER TABLE releases DROP COLUMN IF EXISTS last_worker_error;
ALTER TABLE releases DROP COLUMN IF EXISTS command_id;
ALTER TABLE releases DROP COLUMN IF EXISTS worker_attempts;
ALTER TABLE releases DROP COLUMN IF EXISTS worker_lease_generation;
ALTER TABLE releases DROP COLUMN IF EXISTS worker_lease_expires_at;
ALTER TABLE releases DROP COLUMN IF EXISTS worker_owner;
ALTER TABLE releases DROP COLUMN IF EXISTS execution_requested_by;
