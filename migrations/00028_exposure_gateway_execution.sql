-- +goose Up
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS command_id uuid REFERENCES agent_commands(id);
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS operation_id uuid REFERENCES operations(id);
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS failure_code text;
ALTER TABLE exposures ADD COLUMN IF NOT EXISTS failure_message text;

ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS service_name text;
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS route_name text;
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS diagnostics jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;

CREATE UNIQUE INDEX IF NOT EXISTS exposures_command_uidx ON exposures(command_id) WHERE command_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS exposures_tenant_status_idx ON exposures(tenant_id,status,updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS exposures_tenant_status_idx;
DROP INDEX IF EXISTS exposures_command_uidx;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS resource_version;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS diagnostics;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS route_name;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS service_name;
ALTER TABLE exposures DROP COLUMN IF EXISTS failure_message;
ALTER TABLE exposures DROP COLUMN IF EXISTS failure_code;
ALTER TABLE exposures DROP COLUMN IF EXISTS operation_id;
ALTER TABLE exposures DROP COLUMN IF EXISTS command_id;
