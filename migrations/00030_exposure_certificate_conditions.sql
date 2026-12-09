-- +goose Up
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS certificate_name text;
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS last_reconciled_at timestamptz;

CREATE INDEX IF NOT EXISTS certificates_status_idx ON certificates(status,updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS certificates_status_idx;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS last_reconciled_at;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS certificate_name;
