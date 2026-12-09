#!/usr/bin/env bash
set -euo pipefail

export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"
for port in 15174 18088; do
  if lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    echo "governance OIDC E2E port $port is already occupied" >&2
    exit 1
  fi
done

postgres_container="$(docker ps --filter 'label=com.docker.compose.project=kupilot-dev' --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}')"
[[ -n "$postgres_container" ]] || { echo "kupilot-dev PostgreSQL is not running" >&2; exit 1; }
suffix="$(openssl rand -hex 4)"
tenant_id="10000000-0000-0000-0000-000000000001"
requester_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
verifier_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
approver_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
executor_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
developer_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
project_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
environment_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
application_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
artifact_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
cluster_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
target_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
quota_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
release_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"

cleanup() {
  docker exec -i "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 \
    -v release_id="$release_id" -v application_id="$application_id" -v environment_id="$environment_id" \
    -v project_id="$project_id" -v artifact_id="$artifact_id" -v target_id="$target_id" -v quota_id="$quota_id" \
    -v cluster_id="$cluster_id" -v requester_id="$requester_id" -v verifier_id="$verifier_id" \
    -v approver_id="$approver_id" -v executor_id="$executor_id" -v developer_id="$developer_id" <<'SQL' >/dev/null 2>&1 || true
BEGIN;
DELETE FROM audit_events WHERE actor_id=ANY(ARRAY[:'requester_id',:'verifier_id',:'approver_id',:'executor_id',:'developer_id']::uuid[])
  OR resource_id=ANY(ARRAY[:'release_id',:'application_id',:'environment_id',:'project_id',:'artifact_id',:'target_id',:'quota_id']::uuid[]);
DELETE FROM outbox_events WHERE aggregate_id=ANY(ARRAY[:'release_id',:'application_id',:'environment_id',:'project_id',:'artifact_id',:'target_id',:'quota_id']::uuid[])
  OR aggregate_id IN (SELECT id FROM approvals WHERE release_id=:'release_id')
  OR aggregate_id IN (SELECT id FROM test_verifications WHERE release_id=:'release_id');
DELETE FROM idempotency_records WHERE operation LIKE '%' || :'release_id' || '%'
  OR resource_id=ANY(ARRAY[:'release_id',:'application_id',:'environment_id',:'project_id',:'artifact_id',:'target_id',:'quota_id']::uuid[])
  OR resource_id IN (SELECT id FROM approvals WHERE release_id=:'release_id')
  OR resource_id IN (SELECT id FROM test_verifications WHERE release_id=:'release_id');
UPDATE releases SET reservation_id=NULL,command_id=NULL WHERE id=:'release_id';
DELETE FROM placement_reservations WHERE release_id=:'release_id';
DELETE FROM approvals WHERE release_id=:'release_id';
DELETE FROM test_verifications WHERE release_id=:'release_id';
DELETE FROM release_snapshots WHERE release_id=:'release_id';
DELETE FROM releases WHERE id=:'release_id';
DELETE FROM quota_policies WHERE id=:'quota_id';
DELETE FROM placement_targets WHERE id=:'target_id';
DELETE FROM artifacts WHERE id=:'artifact_id';
DELETE FROM applications WHERE id=:'application_id';
DELETE FROM environments WHERE id=:'environment_id';
DELETE FROM projects WHERE id=:'project_id';
DELETE FROM clusters WHERE id=:'cluster_id';
DELETE FROM role_bindings WHERE user_id=ANY(ARRAY[:'requester_id',:'verifier_id',:'approver_id',:'executor_id',:'developer_id']::uuid[]);
DELETE FROM tenant_members WHERE user_id=ANY(ARRAY[:'requester_id',:'verifier_id',:'approver_id',:'executor_id',:'developer_id']::uuid[]);
DELETE FROM users WHERE id=ANY(ARRAY[:'requester_id',:'verifier_id',:'approver_id',:'executor_id',:'developer_id']::uuid[]);
COMMIT;
SQL
}
trap cleanup EXIT

make db-migrate >/dev/null
docker compose -p kupilot-dev --env-file .env.example -f deploy/dev/compose.yml up -d --force-recreate dex >/dev/null
for _ in $(seq 1 30); do
  curl --noproxy '*' --fail --silent http://127.0.0.1:18081/dex/.well-known/openid-configuration >/dev/null 2>&1 && break
  sleep 1
done
curl --noproxy '*' --fail --silent http://127.0.0.1:18081/dex/.well-known/openid-configuration >/dev/null

docker exec -i "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 \
  -v tenant_id="$tenant_id" -v suffix="$suffix" -v requester_id="$requester_id" -v verifier_id="$verifier_id" \
  -v approver_id="$approver_id" -v executor_id="$executor_id" -v developer_id="$developer_id" \
  -v project_id="$project_id" -v environment_id="$environment_id" -v application_id="$application_id" \
  -v artifact_id="$artifact_id" -v cluster_id="$cluster_id" -v target_id="$target_id" -v quota_id="$quota_id" -v release_id="$release_id" <<'SQL' >/dev/null
BEGIN;
INSERT INTO users(id,idp_subject,email,display_name,status) VALUES
(:'requester_id','ChFlMmUtb3BzLXJlcXVlc3RlchIFbG9jYWw','requester@kupilot.local','生产申请人','active'),
(:'verifier_id','ChFlMmUtdGVzdC12ZXJpZmllchIFbG9jYWw','verifier@kupilot.local','测试验证人','active'),
(:'approver_id','ChdlMmUtcHJvZHVjdGlvbi1hcHByb3ZlchIFbG9jYWw','approver@kupilot.local','生产审批人','active'),
(:'executor_id','ChBlMmUtb3BzLWV4ZWN1dG9yEgVsb2NhbA','executor@kupilot.local','独立执行人','active'),
(:'developer_id','ChRlMmUtZGV2ZWxvcGVyLXZpZXdlchIFbG9jYWw','developer@kupilot.local','开发只读','active');
INSERT INTO tenant_members(tenant_id,user_id,status)
SELECT :'tenant_id',id,'active' FROM users WHERE id=ANY(ARRAY[:'requester_id',:'verifier_id',:'approver_id',:'executor_id',:'developer_id']::uuid[]);
INSERT INTO role_bindings(id,tenant_id,user_id,role_id)
SELECT gen_random_uuid(),:'tenant_id',mapping.user_id,r.id
FROM (VALUES
  (:'requester_id'::uuid,'ops_release'),(:'requester_id'::uuid,'production_approver'),
  (:'verifier_id'::uuid,'test_verifier'),(:'approver_id'::uuid,'production_approver'),
  (:'executor_id'::uuid,'ops_release'),(:'developer_id'::uuid,'developer_viewer')
) mapping(user_id,role_code)
JOIN roles r ON r.tenant_id=:'tenant_id' AND r.code=mapping.role_code;
INSERT INTO projects(id,tenant_id,name,slug,updated_at) VALUES(:'project_id',:'tenant_id','OIDC 生产治理 ' || :'suffix','oidc-governance-' || :'suffix',now()+interval '1 day');
INSERT INTO environments(id,tenant_id,project_id,name,type) VALUES(:'environment_id',:'tenant_id',:'project_id','生产环境','production');
INSERT INTO applications(id,tenant_id,project_id,name,slug,workload_kind,updated_at) VALUES(:'application_id',:'tenant_id',:'project_id','OIDC 治理应用','oidc-app-' || :'suffix','Deployment',now()+interval '1 day');
INSERT INTO artifacts(id,tenant_id,application_id,image_repository,image_digest,test_status) VALUES(:'artifact_id',:'tenant_id',:'application_id','registry.local/oidc-governance','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','passed');
INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES(:'cluster_id','oidc-governance-' || :'suffix','external','v1.32.0','kind','ready');
INSERT INTO placement_targets(id,tenant_id,environment_id,cluster_id,region,capabilities,status,cpu_millis,memory_bytes,replicas)
VALUES(:'target_id',:'tenant_id',:'environment_id',:'cluster_id','kind','{"architecture":"amd64"}','available',2000,2147483648,4);
INSERT INTO quota_policies(id,tenant_id,environment_id,cpu_millis,memory_bytes,replicas) VALUES(:'quota_id',:'tenant_id',:'environment_id',2000,2147483648,4);
INSERT INTO releases(id,tenant_id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,desired_spec)
VALUES(:'release_id',:'tenant_id',:'application_id',:'environment_id',:'artifact_id',1,'rolling','draft',:'requester_id',jsonb_build_object('placement_target_id',:'target_id','required_capabilities',jsonb_build_object('architecture','amd64'),'replicas',1,'cpu_millis',100,'memory_bytes',67108864));
INSERT INTO release_snapshots(release_id,manifest,image_digest,config_refs,checksum)
VALUES(:'release_id','{}','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','[]','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
COMMIT;
SQL

read -r seeded_users seeded_members seeded_bindings <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT (SELECT count(*) FROM users WHERE idp_subject IN ('ChFlMmUtb3BzLXJlcXVlc3RlchIFbG9jYWw','ChFlMmUtdGVzdC12ZXJpZmllchIFbG9jYWw','ChdlMmUtcHJvZHVjdGlvbi1hcHByb3ZlchIFbG9jYWw','ChBlMmUtb3BzLWV4ZWN1dG9yEgVsb2NhbA','ChRlMmUtZGV2ZWxvcGVyLXZpZXdlchIFbG9jYWw')),(SELECT count(*) FROM tenant_members WHERE user_id=ANY(ARRAY['$requester_id','$verifier_id','$approver_id','$executor_id','$developer_id']::uuid[])),(SELECT count(*) FROM role_bindings WHERE user_id=ANY(ARRAY['$requester_id','$verifier_id','$approver_id','$executor_id','$developer_id']::uuid[]));")"
[[ "$seeded_users" == "5" && "$seeded_members" == "5" && "$seeded_bindings" == "6" ]] || { echo "governance identity fixture mismatch: users=$seeded_users members=$seeded_members bindings=$seeded_bindings" >&2; exit 1; }

E2E_GOVERNANCE_RELEASE_ID="$release_id" pnpm --dir apps/web exec playwright test --config=playwright.governance.config.ts
echo "OIDC governance Headless E2E passed: release=$release_id"
