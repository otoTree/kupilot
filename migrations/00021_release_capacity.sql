-- +goose Up
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS tenant_id uuid REFERENCES tenants(id);
UPDATE placement_targets pt SET tenant_id=e.tenant_id FROM environments e WHERE e.id=pt.environment_id AND pt.tenant_id IS NULL;
ALTER TABLE placement_targets ALTER COLUMN tenant_id SET NOT NULL;
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS cpu_millis bigint NOT NULL DEFAULT 0;
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS memory_bytes bigint NOT NULL DEFAULT 0;
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS replicas integer NOT NULL DEFAULT 0;
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS resource_version bigint NOT NULL DEFAULT 1;
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE placement_targets ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE placement_reservations ADD COLUMN IF NOT EXISTS release_id uuid REFERENCES releases(id);
ALTER TABLE placement_reservations ADD COLUMN IF NOT EXISTS cpu_millis bigint NOT NULL DEFAULT 0;
ALTER TABLE placement_reservations ADD COLUMN IF NOT EXISTS memory_bytes bigint NOT NULL DEFAULT 0;
ALTER TABLE placement_reservations ADD COLUMN IF NOT EXISTS replicas integer NOT NULL DEFAULT 0;
ALTER TABLE placement_reservations ADD COLUMN IF NOT EXISTS released_at timestamptz;

CREATE UNIQUE INDEX IF NOT EXISTS quota_policies_tenant_environment_uidx
ON quota_policies(tenant_id,COALESCE(environment_id,'00000000-0000-0000-0000-000000000000'::uuid));
CREATE UNIQUE INDEX IF NOT EXISTS placement_reservations_release_uidx
ON placement_reservations(release_id) WHERE release_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS placement_targets_tenant_environment_idx
ON placement_targets(tenant_id,environment_id,status);
CREATE INDEX IF NOT EXISTS placement_reservations_active_idx
ON placement_reservations(tenant_id,target_id,status,expires_at);

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT r.id,p.resource_type,p.action FROM roles r
CROSS JOIN (VALUES ('placement','read'),('quota','read')) AS p(resource_type,action)
WHERE r.code IN ('enterprise_admin','ops_release','developer_viewer','test_verifier','production_approver')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r
WHERE rp.role_id=r.id AND rp.resource_type IN ('placement','quota') AND rp.action='read';
DROP INDEX IF EXISTS placement_reservations_active_idx;
DROP INDEX IF EXISTS placement_targets_tenant_environment_idx;
DROP INDEX IF EXISTS placement_reservations_release_uidx;
DROP INDEX IF EXISTS quota_policies_tenant_environment_uidx;
ALTER TABLE placement_reservations DROP COLUMN IF EXISTS released_at;
ALTER TABLE placement_reservations DROP COLUMN IF EXISTS replicas;
ALTER TABLE placement_reservations DROP COLUMN IF EXISTS memory_bytes;
ALTER TABLE placement_reservations DROP COLUMN IF EXISTS cpu_millis;
ALTER TABLE placement_reservations DROP COLUMN IF EXISTS release_id;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS updated_at;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS created_at;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS resource_version;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS replicas;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS memory_bytes;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS cpu_millis;
ALTER TABLE placement_targets DROP COLUMN IF EXISTS tenant_id;
