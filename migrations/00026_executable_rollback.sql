-- +goose Up
ALTER TABLE releases ADD COLUMN IF NOT EXISTS rollback_target_release_id uuid REFERENCES releases(id);
ALTER TABLE releases ADD COLUMN IF NOT EXISTS rollback_replaced_reservation_id uuid REFERENCES placement_reservations(id);
ALTER TABLE releases ADD COLUMN IF NOT EXISTS rollback_source_status text;
CREATE INDEX IF NOT EXISTS releases_rollback_target_idx
ON releases(rollback_target_release_id) WHERE rollback_target_release_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS releases_rollback_target_idx;
ALTER TABLE releases DROP COLUMN IF EXISTS rollback_replaced_reservation_id;
ALTER TABLE releases DROP COLUMN IF EXISTS rollback_target_release_id;
ALTER TABLE releases DROP COLUMN IF EXISTS rollback_source_status;
