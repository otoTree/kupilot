-- +goose Up
INSERT INTO role_permissions(role_id,resource_type,action)
SELECT id,'cluster_resource','read'
FROM roles
WHERE code IN ('enterprise_admin','ops_release','test_verifier','developer_viewer','audit_viewer')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions rp
USING roles r
WHERE rp.role_id=r.id
  AND rp.resource_type='cluster_resource'
  AND r.code IN ('enterprise_admin','ops_release','test_verifier','developer_viewer','audit_viewer');
