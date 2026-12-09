-- +goose Up
ALTER TABLE releases ADD COLUMN IF NOT EXISTS paused_from_status text;
ALTER TABLE releases ADD COLUMN IF NOT EXISTS paused_at timestamptz;

ALTER TABLE release_reports ADD COLUMN IF NOT EXISTS tenant_id uuid REFERENCES tenants(id);
UPDATE release_reports rr
SET tenant_id=r.tenant_id
FROM releases r
WHERE r.id=rr.release_id AND rr.tenant_id IS NULL;
ALTER TABLE release_reports ALTER COLUMN tenant_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS release_reports_tenant_generated_idx
ON release_reports(tenant_id,generated_at DESC);

CREATE OR REPLACE FUNCTION reject_release_report_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'release reports are immutable' USING ERRCODE='55000';
END;
$$;
DROP TRIGGER IF EXISTS release_reports_immutable_update ON release_reports;
CREATE TRIGGER release_reports_immutable_update
BEFORE UPDATE ON release_reports
FOR EACH ROW EXECUTE FUNCTION reject_release_report_update();

INSERT INTO role_permissions(role_id,resource_type,action)
SELECT r.id,'release',p.action
FROM roles r
CROSS JOIN (VALUES ('pause'),('resume'),('complete')) AS p(action)
WHERE r.code IN ('enterprise_admin','ops_release')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r
WHERE rp.role_id=r.id AND r.code IN ('enterprise_admin','ops_release')
  AND rp.resource_type='release' AND rp.action IN ('pause','resume','complete');
DROP TRIGGER IF EXISTS release_reports_immutable_update ON release_reports;
DROP FUNCTION IF EXISTS reject_release_report_update();
DROP INDEX IF EXISTS release_reports_tenant_generated_idx;
ALTER TABLE release_reports DROP COLUMN IF EXISTS tenant_id;
ALTER TABLE releases DROP COLUMN IF EXISTS paused_at;
ALTER TABLE releases DROP COLUMN IF EXISTS paused_from_status;
