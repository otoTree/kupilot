-- +goose Up
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS discovery_source text NOT NULL DEFAULT 'manual' CHECK(discovery_source IN ('manual','agent'));
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS provisioner text NOT NULL DEFAULT '';
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS volume_binding_mode text NOT NULL DEFAULT '';
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS discovered_uid text NOT NULL DEFAULT '';
ALTER TABLE storage_profiles ADD COLUMN IF NOT EXISTS last_discovered_at timestamptz;

-- +goose Down
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS last_discovered_at;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS discovered_uid;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS volume_binding_mode;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS provisioner;
ALTER TABLE storage_profiles DROP COLUMN IF EXISTS discovery_source;
