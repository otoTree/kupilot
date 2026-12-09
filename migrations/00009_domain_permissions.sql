-- +goose Up
INSERT INTO role_permissions(role_id, resource_type, action)
SELECT r.id, p.resource_type, p.action
FROM roles r
CROSS JOIN (VALUES
  ('infrastructure','read'),('infrastructure','manage'),
  ('host','read'),('host','manage'),('cluster','read'),('cluster','manage'),
  ('provisioning','read'),('provisioning','manage'),('artifact','read'),('artifact','create'),
  ('release','rollback'),('exposure','read'),('exposure','manage'),('volume','read'),('volume','manage')
) AS p(resource_type, action)
WHERE r.code IN ('enterprise_admin','ops_release')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE resource_type IN ('infrastructure','host','cluster','provisioning','artifact','exposure','volume');
