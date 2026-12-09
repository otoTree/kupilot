-- +goose Up
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS detached_at timestamptz;
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS deleted_at timestamptz;

-- +goose Down
ALTER TABLE application_volumes DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS detached_at;
