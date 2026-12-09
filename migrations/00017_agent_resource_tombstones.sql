-- +goose Up
ALTER TABLE cluster_resource_summaries
    ADD COLUMN IF NOT EXISTS deleted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE cluster_resource_summaries DROP COLUMN IF EXISTS deleted;
