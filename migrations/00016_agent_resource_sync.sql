-- +goose Up
ALTER TABLE cluster_resource_summaries
    ADD COLUMN IF NOT EXISTS snapshot_id text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS agent_resource_snapshots (
    cluster_id uuid NOT NULL REFERENCES clusters(id),
    snapshot_id text NOT NULL,
    agent_id text NOT NULL,
    message_id text NOT NULL UNIQUE,
    full_snapshot boolean NOT NULL,
    resource_count integer NOT NULL CHECK(resource_count >= 0),
    capabilities jsonb NOT NULL DEFAULT '[]'::jsonb,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(cluster_id,snapshot_id)
);
CREATE INDEX IF NOT EXISTS agent_resource_snapshots_received_idx
    ON agent_resource_snapshots(cluster_id,received_at DESC);

-- +goose Down
DROP TABLE IF EXISTS agent_resource_snapshots;
ALTER TABLE cluster_resource_summaries DROP COLUMN IF EXISTS snapshot_id;
