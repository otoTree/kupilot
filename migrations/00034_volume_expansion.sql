-- +goose Up
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS requested_capacity_bytes bigint NOT NULL DEFAULT 0;
UPDATE application_volumes SET requested_capacity_bytes=capacity_bytes WHERE requested_capacity_bytes=0;
ALTER TABLE application_volumes ADD COLUMN IF NOT EXISTS expansion_status text NOT NULL DEFAULT 'idle'
    CHECK(expansion_status IN ('idle','expanding','succeeded','failed'));
ALTER TABLE volume_bindings ADD COLUMN IF NOT EXISTS capacity_bytes bigint NOT NULL DEFAULT 0;
UPDATE volume_bindings vb SET capacity_bytes=av.capacity_bytes
FROM application_volumes av WHERE av.id=vb.volume_id AND vb.capacity_bytes=0;

-- +goose Down
ALTER TABLE volume_bindings DROP COLUMN IF EXISTS capacity_bytes;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS expansion_status;
ALTER TABLE application_volumes DROP COLUMN IF EXISTS requested_capacity_bytes;
