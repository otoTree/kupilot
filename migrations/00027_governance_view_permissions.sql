-- +goose Up
INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'environment','read' FROM roles
WHERE code IN ('test_verifier','production_approver')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp USING roles r
WHERE rp.role_id=r.id AND r.code IN ('test_verifier','production_approver')
  AND rp.resource_type='environment' AND rp.action='read';
