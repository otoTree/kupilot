-- +goose Up
INSERT INTO role_permissions(role_id, resource_type, action)
SELECT r.id, p.resource_type, p.action
FROM roles r
CROSS JOIN (VALUES ('release','read'),('release','create'),('release','submit'),('release','execute')) AS p(resource_type, action)
WHERE r.code='enterprise_admin'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r WHERE rp.role_id=r.id AND r.code='enterprise_admin' AND rp.resource_type='release' AND rp.action IN ('read','create','submit','execute');
