-- +goose Up
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS cluster_id uuid REFERENCES clusters(id);
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS storage_class text;
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS allow_expansion boolean NOT NULL DEFAULT false;
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;

ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS command_id uuid REFERENCES agent_commands(id);
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS operation_id uuid REFERENCES operations(id);
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS failure_code text;
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS failure_message text;

ALTER TABLE volume_bindings ADD COLUMN IF NOT EXISTS diagnostics jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE volume_bindings ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;

CREATE UNIQUE INDEX IF NOT EXISTS application_volumes_command_uidx ON application_volumes(command_id) WHERE command_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS storage_profiles_cluster_class_uidx ON storage_profiles(cluster_id,storage_class) WHERE cluster_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS storage_profiles_cluster_class_uidx;
DROP INDEX IF EXISTS application_volumes_command_uidx;
ALTER TABLE volume_bindings DROP COLUMN IF EXISTS resource_version;
ALTER TABLE volume_bindings DROP COLUMN IF EXISTS diagnostics;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS failure_message;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS failure_code;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS operation_id;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS command_id;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS resource_version;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS allow_expansion;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS storage_class;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS cluster_id;
