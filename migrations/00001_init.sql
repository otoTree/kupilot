-- +goose Up
CREATE TABLE IF NOT EXISTS schema_metadata (
    id uuid PRIMARY KEY,
    component text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS operations (
    id uuid PRIMARY KEY,
    resource_type text NOT NULL,
    resource_id uuid,
    operation_type text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending','running','succeeded','failed','cancelling','cancelled')),
    idempotency_key text NOT NULL,
    request_hash text NOT NULL,
    result jsonb,
    error jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (operation_type, idempotency_key)
);

CREATE TABLE IF NOT EXISTS outbox_events (
    event_id uuid PRIMARY KEY,
    aggregate_type text NOT NULL,
    aggregate_id uuid NOT NULL,
    event_type text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    attempts integer NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS outbox_unpublished_idx ON outbox_events (created_at) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS outbox_events;
DROP TABLE IF EXISTS operations;
DROP TABLE IF EXISTS schema_metadata;

