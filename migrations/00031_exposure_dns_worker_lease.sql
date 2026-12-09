-- +goose Up
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS dns_worker_owner text;
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS dns_worker_lease_expires_at timestamptz;
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS dns_worker_generation bigint NOT NULL DEFAULT 0;
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS dns_attempts integer NOT NULL DEFAULT 0;
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS dns_next_attempt_at timestamptz;

CREATE INDEX IF NOT EXISTS exposures_dns_work_idx ON exposures(status,dns_next_attempt_at,updated_at);

-- +goose Down
DROP INDEX IF EXISTS exposures_dns_work_idx;
ALTER TABLE exposures DROP COLUMN IF EXISTS dns_next_attempt_at;
ALTER TABLE exposures DROP COLUMN IF EXISTS dns_attempts;
ALTER TABLE exposures DROP COLUMN IF EXISTS dns_worker_generation;
ALTER TABLE exposures DROP COLUMN IF EXISTS dns_worker_lease_expires_at;
ALTER TABLE exposures DROP COLUMN IF EXISTS dns_worker_owner;
