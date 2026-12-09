-- +goose Up
ALTER TABLE releases ADD COLUMN IF NOT EXISTS release_window_start timestamptz;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS release_window_end timestamptz;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS governance_checksum text NOT NULL DEFAULT '';

ALTER TABLE test_verifications ADD COLUMN IF NOT EXISTS tenant_id uuid REFERENCES tenants(id);
UPDATE test_verifications tv SET tenant_id=r.tenant_id FROM releases r WHERE r.id=tv.release_id AND tv.tenant_id IS NULL;
ALTER TABLE test_verifications ALTER COLUMN tenant_id SET NOT NULL;
ALTER TABLE test_verifications ADD COLUMN IF NOT EXISTS snapshot_checksum text NOT NULL DEFAULT '';
UPDATE test_verifications tv SET snapshot_checksum=rs.checksum FROM release_snapshots rs WHERE rs.release_id=tv.release_id AND tv.snapshot_checksum='';
ALTER TABLE test_verifications ADD COLUMN IF NOT EXISTS evidence jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE test_verifications ADD COLUMN IF NOT EXISTS expires_at timestamptz NOT NULL DEFAULT (now()+interval '24 hours');
CREATE INDEX IF NOT EXISTS test_verifications_release_created_idx ON test_verifications(tenant_id,release_id,created_at DESC);

ALTER TABLE approvals ADD COLUMN IF NOT EXISTS snapshot_checksum text NOT NULL DEFAULT '';
UPDATE approvals a SET snapshot_checksum=rs.checksum FROM release_snapshots rs WHERE rs.release_id=a.release_id AND a.snapshot_checksum='';
ALTER TABLE approvals ADD COLUMN IF NOT EXISTS revoked_at timestamptz;
ALTER TABLE approvals ADD COLUMN IF NOT EXISTS revoke_reason text;
ALTER TABLE approvals DROP CONSTRAINT IF EXISTS approvals_release_id_status_key;
CREATE UNIQUE INDEX IF NOT EXISTS approvals_one_pending_per_release_idx ON approvals(release_id) WHERE status='pending';

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT r.id,p.resource_type,p.action FROM roles r
CROSS JOIN (VALUES ('release','read'),('release','execute')) AS p(resource_type,action)
WHERE r.code='ops_release'
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'approval','read' FROM roles WHERE code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='approval' AND rp.action='read';
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='ops_release' AND rp.resource_type='release' AND rp.action='read';
DROP INDEX IF EXISTS approvals_one_pending_per_release_idx;
ALTER TABLE approvals ADD CONSTRAINT approvals_release_id_status_key UNIQUE(release_id,status);
ALTER TABLE approvals DROP COLUMN IF EXISTS revoke_reason;
ALTER TABLE approvals DROP COLUMN IF EXISTS revoked_at;
ALTER TABLE approvals DROP COLUMN IF EXISTS snapshot_checksum;
DROP INDEX IF EXISTS test_verifications_release_created_idx;
ALTER TABLE test_verifications DROP COLUMN IF EXISTS expires_at;
ALTER TABLE test_verifications DROP COLUMN IF EXISTS evidence;
ALTER TABLE test_verifications DROP COLUMN IF EXISTS snapshot_checksum;
ALTER TABLE test_verifications DROP COLUMN IF EXISTS tenant_id;
ALTER TABLE releases DROP COLUMN IF EXISTS release_window_end;
ALTER TABLE releases DROP COLUMN IF EXISTS release_window_start;
ALTER TABLE releases DROP COLUMN IF EXISTS governance_checksum;
