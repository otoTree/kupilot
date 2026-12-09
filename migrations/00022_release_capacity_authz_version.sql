-- +goose Up
UPDATE tenants t SET authz_version=authz_version+1,updated_at=now()
WHERE EXISTS (
  SELECT 1 FROM roles r JOIN role_permissions rp ON rp.role_id=r.id
  WHERE r.tenant_id=t.id AND rp.resource_type IN ('placement','quota')
);

-- +goose Down
UPDATE tenants t SET authz_version=authz_version+1,updated_at=now()
WHERE EXISTS (SELECT 1 FROM roles r WHERE r.tenant_id=t.id);
