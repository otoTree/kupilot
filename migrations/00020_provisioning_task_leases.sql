-- +goose Up
ALTER TABLE provisioning_tasks
    ADD COLUMN IF NOT EXISTS lease_owner text,
    ADD COLUMN IF NOT EXISTS lease_expires_at timestamptz,
    ADD COLUMN IF NOT EXISTS lease_generation bigint NOT NULL DEFAULT 0;

ALTER TABLE provisioning_steps
    ADD COLUMN IF NOT EXISTS lease_generation bigint NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS provisioning_tasks_lease_idx
    ON provisioning_tasks (lease_expires_at)
    WHERE lease_owner IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS provisioning_tasks_lease_idx;
ALTER TABLE provisioning_steps DROP COLUMN IF EXISTS lease_generation;
ALTER TABLE provisioning_tasks
    DROP COLUMN IF EXISTS lease_generation,
    DROP COLUMN IF EXISTS lease_expires_at,
    DROP COLUMN IF EXISTS lease_owner;
