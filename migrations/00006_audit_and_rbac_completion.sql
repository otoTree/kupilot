-- +goose Up
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS source_ip text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS user_agent text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS trace_id text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS error_code text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS operation_id uuid;

-- +goose Down
ALTER TABLE audit_events DROP COLUMN IF EXISTS operation_id;
ALTER TABLE audit_events DROP COLUMN IF EXISTS error_code;
ALTER TABLE audit_events DROP COLUMN IF EXISTS trace_id;
ALTER TABLE audit_events DROP COLUMN IF EXISTS user_agent;
ALTER TABLE audit_events DROP COLUMN IF EXISTS source_ip;
