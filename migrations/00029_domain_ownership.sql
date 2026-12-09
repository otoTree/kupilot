-- +goose Up
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS domain_type text NOT NULL DEFAULT 'custom';
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS ownership_status text NOT NULL DEFAULT 'verified';
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS verification_record_name text;
ALTER TABLE domain_bindings ADD COLUMN IF NOT EXISTS verified_at timestamptz;

UPDATE domain_bindings SET verified_at=COALESCE(verified_at,created_at) WHERE ownership_status='verified';
ALTER TABLE domain_bindings ALTER COLUMN ownership_status SET DEFAULT 'pending';

ALTER TABLE domain_bindings DROP CONSTRAINT IF EXISTS domain_bindings_domain_type_check;
ALTER TABLE domain_bindings ADD CONSTRAINT domain_bindings_domain_type_check CHECK(domain_type IN ('managed','custom'));
ALTER TABLE domain_bindings DROP CONSTRAINT IF EXISTS domain_bindings_ownership_status_check;
ALTER TABLE domain_bindings ADD CONSTRAINT domain_bindings_ownership_status_check CHECK(ownership_status IN ('pending','verified','failed'));

-- +goose Down
ALTER TABLE domain_bindings DROP CONSTRAINT IF EXISTS domain_bindings_ownership_status_check;
ALTER TABLE domain_bindings DROP CONSTRAINT IF EXISTS domain_bindings_domain_type_check;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS verified_at;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS verification_record_name;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS ownership_status;
ALTER TABLE domain_bindings DROP COLUMN IF EXISTS domain_type;
