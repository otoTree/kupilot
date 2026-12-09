#!/usr/bin/env bash
set -euo pipefail

export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"
api="${KUPILOT_E2E_API:-http://127.0.0.1:18080/api/v1}"
postgres_container="$(docker ps --filter 'label=com.docker.compose.project=kupilot-dev' --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}')"
[[ -n "$postgres_container" && "$(printf '%s\n' "$postgres_container" | wc -l | tr -d ' ')" == "1" ]] || { echo "expected exactly one kupilot-dev PostgreSQL container" >&2; exit 1; }

suffix="$(openssl rand -hex 4)"
cluster_id=""
temp_dir="$(mktemp -d)"
cleanup() {
  rm -rf "$temp_dir"
  [[ -n "$cluster_id" ]] || return
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; CREATE TEMP TABLE cleanup_agent_command_ops(id uuid) ON COMMIT DROP; INSERT INTO cleanup_agent_command_ops SELECT operation_id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_command_receipts WHERE command_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM operation_events WHERE operation_id IN (SELECT id FROM cleanup_agent_command_ops); DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM agent_commands WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operations WHERE id IN (SELECT id FROM cleanup_agent_command_ops); COMMIT;" >/dev/null
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "DELETE FROM agent_inbound_messages WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;" >/dev/null
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; DELETE FROM agent_registration_events WHERE cluster_id='$cluster_id'::uuid; DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_bootstrap_sessions WHERE cluster_id='$cluster_id'::uuid; DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR resource_id='$cluster_id'::uuid; DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR aggregate_id='$cluster_id'::uuid; DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR resource_id='$cluster_id'::uuid; DELETE FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operation_events WHERE operation_id IN (SELECT operation_id FROM provisioning_tasks WHERE cluster_id='$cluster_id'::uuid); DELETE FROM provisioning_tasks WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operations WHERE resource_id='$cluster_id'::uuid; DELETE FROM cluster_hosts WHERE cluster_id='$cluster_id'::uuid; DELETE FROM clusters WHERE id='$cluster_id'::uuid; COMMIT;" >/dev/null
}
trap cleanup EXIT
curl --noproxy '*' --retry 10 --retry-delay 1 --retry-all-errors --fail --silent --show-error "$api/health" >/dev/null

cluster_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters" -H 'Content-Type: application/json' -H "Idempotency-Key: e2e-cluster-$suffix" --data "{\"name\":\"agent-e2e-$suffix\",\"distribution\":\"external\",\"kubernetes_version\":\"v1.32.0\",\"region\":\"kind\",\"host_ids\":[]}")"
cluster_id="$(ruby -rjson -e 'puts JSON.parse(STDIN.read).dig("data","cluster","id")' <<<"$cluster_response")"
[[ "$cluster_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "cluster creation did not return a UUID" >&2; exit 1; }

token_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters/$cluster_id/registration-tokens" -H 'Content-Type: application/json' -H "Idempotency-Key: e2e-token-$suffix" --data '{"label":"kind-e2e","ttl_seconds":900}')"
token="$(ruby -rjson -e 'puts JSON.parse(STDIN.read).dig("data","token")' <<<"$token_response")"
[[ "$token" == kpr_* ]] || { echo "token issue did not return one-time plaintext" >&2; exit 1; }

openssl ecparam -genkey -name prime256v1 -noout -out "$temp_dir/agent.key"
openssl req -new -key "$temp_dir/agent.key" -subj "/CN=agent-$suffix" -out "$temp_dir/agent.csr"
public_key_fingerprint="sha256:$(openssl pkey -in "$temp_dir/agent.key" -pubout -outform DER 2>/dev/null | openssl dgst -sha256 -hex | awk '{print $NF}')"
exchange_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
exchange_body="{\"token\":\"$token\",\"cluster_id\":\"$cluster_id\",\"exchange_id\":\"$exchange_id\",\"agent_id\":\"agent-$suffix\",\"protocol_version\":\"v1\",\"public_key_fingerprint\":\"$public_key_fingerprint\"}"
first_exchange="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/agent/registrations:exchange" -H 'Content-Type: application/json' --data "$exchange_body")"
replayed_exchange="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/agent/registrations:exchange" -H 'Content-Type: application/json' --data "$exchange_body")"
first_session="$(ruby -rjson -e 'puts JSON.parse(STDIN.read).dig("data","id")' <<<"$first_exchange")"
replayed_session="$(ruby -rjson -e 'puts JSON.parse(STDIN.read).dig("data","id")' <<<"$replayed_exchange")"
[[ -n "$first_session" && "$first_session" == "$replayed_session" ]] || { echo "identical exchange did not replay the same session" >&2; exit 1; }

certificate_body="$(ruby -rjson -e 'puts JSON.generate(csr_pem: File.read(ARGV[0]))' "$temp_dir/agent.csr")"
certificate_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/agent/bootstrap-sessions/$first_session/certificate" -H 'Content-Type: application/json' --data "$certificate_body")"
ruby -rjson -e 'data=JSON.parse(STDIN.read).fetch("data"); abort "certificate missing" if data["certificate_pem"].to_s.empty? || data["ca_certificate_pem"].to_s.empty? || data["status"]!="active"' <<<"$certificate_response"
certificate_list="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/agent-certificates")"
if [[ "$certificate_list" == *"PRIVATE KEY"* || "$certificate_list" == *"certificate_pem"* ]]; then echo "certificate list leaked key or certificate PEM" >&2; exit 1; fi

list_response="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/registration-tokens")"
if [[ "$list_response" == *"$token"* ]]; then echo "registration token plaintext leaked through list API" >&2; exit 1; fi

different_exchange="$(uuidgen | tr '[:upper:]' '[:lower:]')"
status="$(curl --noproxy '*' --silent --output /dev/null --write-out '%{http_code}' -X POST "$api/agent/registrations:exchange" -H 'Content-Type: application/json' --data "${exchange_body/$exchange_id/$different_exchange}")"
[[ "$status" == "401" ]] || { echo "used token accepted a different exchange: HTTP $status" >&2; exit 1; }

echo "agent registration kind HTTP E2E passed: session=$first_session"
